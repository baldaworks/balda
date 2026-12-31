// Package bridge delivers short-lived sealed requests over JetStream.
// Core owns the stream. Replies use private per-request NATS subscriptions.
package bridge

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/baldaworks/balda/api/ingress"
	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	subject = "balda.gateway.in.v1"
	replies = "balda.gateway.reply.v1."
	stream  = "BALDA_GATEWAY_HTTP"
	Timeout = 12 * time.Second
)

type Link struct {
	conn *nats.Conn
	js   jetstream.JetStream
	key  cipher.AEAD
}

// ConnectGateway confines publish acknowledgements to the ingress account's
// inbox. Core uses a separate connection with its own request subjects.
func ConnectGateway(url, keyFile, creds string) (*Link, error) {
	return connect(url, keyFile, creds, nats.CustomInboxPrefix("_INBOX.baldaGateway"))
}

func Connect(url, keyFile, creds string) (*Link, error) {
	return connect(url, keyFile, creds)
}

func connect(url, keyFile, creds string, opts ...nats.Option) (*Link, error) {
	if path := os.Getenv("BALDA_GATEWAY_NATS_URL_FILE"); url == "" && path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.New("cannot read gateway NATS URL file")
		}
		url = strings.TrimSpace(string(data))
	}
	if url == "" || keyFile == "" {
		return nil, errors.New("gateway requires a NATS URL and a key file")
	}
	data, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, fmt.Errorf("read gateway key: %w", err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(key) != 32 {
		return nil, errors.New("gateway key must contain 32 hex-encoded bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	opts = append(opts, nats.Name("balda-gateway"), nats.Timeout(4 * time.Second), nats.MaxReconnects(-1), nats.ReconnectBufSize(0))
	if creds != "" {
		opts = append(opts, nats.UserCredentials(creds))
	}
	nc, err := nats.Connect(url, opts...)
	if err != nil {
		return nil, errors.New("gateway broker connection failed")
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, err
	}
	return &Link{conn: nc, js: js, key: aead}, nil
}

func (l *Link) Close() { l.conn.Close() }

func (l *Link) Call(ctx context.Context, req ingress.Request) (ingress.Response, error) {
	var res ingress.Response
	if !l.conn.IsConnected() {
		return res, nats.ErrDisconnected
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req.Deadline, _ = ctx.Deadline()
	req.ID = uuid.NewString()
	dest := replies + req.ID
	sub, err := l.conn.SubscribeSync(dest)
	if err != nil {
		return res, err
	}
	defer sub.Unsubscribe()
	raw, err := json.Marshal(req)
	if err != nil {
		return res, err
	}
	sealed := l.key.Seal(nil, nil, raw, []byte(subject))
	if _, err = l.js.Publish(ctx, subject, sealed, jetstream.WithMsgID(req.ID), jetstream.WithExpectStream(stream)); err != nil {
		return res, err
	}
	msg, err := sub.NextMsgWithContext(ctx)
	if err != nil {
		return res, err
	}
	plain, err := l.key.Open(nil, nil, msg.Data, []byte(dest))
	if err != nil {
		return res, err
	}
	err = json.Unmarshal(plain, &res)
	return res, err
}

type Handler func(context.Context, ingress.Request) ingress.Response

func (l *Link) Serve(ctx context.Context, handle Handler) (func(context.Context) error, error) {
	s, err := l.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name: stream, Subjects: []string{subject}, Retention: jetstream.WorkQueuePolicy,
		Storage: jetstream.FileStorage, Discard: jetstream.DiscardNew, MaxAge: time.Minute,
		MaxBytes: 128 << 20, MaxMsgs: 2048, Duplicates: 30 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("gateway stream: %w", err)
	}
	c, err := s.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable: "core", AckPolicy: jetstream.AckExplicitPolicy, AckWait: 5 * time.Second,
		MaxAckPending: 32, MaxDeliver: 4,
	})
	if err != nil {
		return nil, fmt.Errorf("gateway consumer: %w", err)
	}
	var pending sync.WaitGroup
	slots := make(chan struct{}, 32)
	cc, err := c.Consume(func(m jetstream.Msg) {
		slots <- struct{}{}
		pending.Add(1)
		go func() {
			defer pending.Done()
			defer func() { <-slots }()
			l.process(m, handle)
		}()
	}, jetstream.PullMaxMessages(32))
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		cc.Stop()
		done := make(chan struct{})
		go func() { <-cc.Closed(); pending.Wait(); close(done) }()
		select {
		case <-done:
			return l.conn.FlushTimeout(time.Second)
		case <-ctx.Done():
			return ctx.Err()
		}
	}, nil
}

func (l *Link) process(m jetstream.Msg, handle Handler) {
	raw, err := l.key.Open(nil, nil, m.Data(), []byte(subject))
	var req ingress.Request
	if err != nil || json.Unmarshal(raw, &req) != nil || uuid.Validate(req.ID) != nil || req.ID != m.Headers().Get("Nats-Msg-Id") || time.Until(req.Deadline) <= 0 || time.Until(req.Deadline) > Timeout+time.Second {
		_ = m.Term()
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), req.Deadline)
	defer cancel()
	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_ = m.InProgress()
			}
		}
	}()
	res := handleSafely(ctx, handle, req)
	dest := replies + req.ID
	data, err := json.Marshal(res)
	if err == nil {
		err = l.conn.Publish(dest, l.key.Seal(nil, nil, data, []byte(dest)))
	}
	if err == nil {
		_ = m.Ack()
	}
}

// A provider handler panic must not terminate the Core consumer process.
func handleSafely(ctx context.Context, handle Handler, req ingress.Request) (res ingress.Response) {
	defer func() {
		if recover() != nil {
			res = ingress.Response{Status: http.StatusInternalServerError}
		}
	}()
	return handle(ctx, req)
}
