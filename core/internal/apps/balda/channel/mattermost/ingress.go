package mattermost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

const (
	commandSkill = "skill"
	// websocketPingInterval is the Mattermost-recommended client ping cadence.
	websocketPingInterval = 30 * time.Second
	// websocketReadLimit caps an inbound frame. Auth challenge frames are small;
	// posted events carry one post, so 1 MiB is generous.
	websocketReadLimit = 1 << 20
	// websocketReconnectBackoff is the delay before re-establishing a dropped
	// connection.
	websocketReconnectBackoff = 5 * time.Second
	// websocketHandshakeTimeout bounds the initial dial.
	websocketHandshakeTimeout = 20 * time.Second
	// websocketMaxConcurrentTasks bounds in-flight inbound processing.
	websocketMaxConcurrentTasks = 16
	// websocketProcessMaxAttempts bounds retries for transient ingress failures.
	websocketProcessMaxAttempts  = 3
	websocketProcessRetryBackoff = 250 * time.Millisecond
	// websocketActionPing is the keepalive action Mattermost accepts on a client frame.
	websocketActionPing = "ping"
)

// Ingress streams Mattermost events over the websocket API and dispatches them
// into the transport-neutral inbound processor.
//
// Mattermost has no per-bot outgoing webhook that preserves threads and edit
// events, and bots cannot receive their own posts as ordinary webhooks, so the
// websocket API is the correct ingress for a bot that must see all message
// kinds (including edits and deletes).
type Ingress struct {
	integrationID string
	processor     InboundProcessor
	client        *Client
	threadLookup  func(context.Context, string) (PostThread, error)
	commands      commandSupport
	enabled       bool
	logger        zerolog.Logger

	botUserID   string
	botUsername string

	mu     sync.Mutex
	conn   *websocket.Conn
	cancel context.CancelFunc
	// processCancel belongs to the worker context. It is deliberately separate
	// from cancel so stopping websocket reads does not abort accepted messages.
	processCancel context.CancelFunc
	done          chan struct{}
	stopped       bool

	// seq is the monotonic outgoing websocket sequence number Mattermost
	// requires on every client frame. Frames without it are rejected with
	// api.web_socket_router.bad_seq.app_error and the server then stops
	// delivering events on that socket.
	seq int64

	processSem chan struct{}
	processWG  sync.WaitGroup
}

// IngressCommandSupport is the optional shared command registry. It is an
// interface so this transport does not import application policy (see the
// transport presentation boundary contract).
type IngressCommandSupport interface {
	Supports(channelType, command string) bool
}

// commandSupport is the legacy alias retained for internal use.
type commandSupport = IngressCommandSupport

// IngressParams configures the Mattermost websocket ingress.
type IngressParams struct {
	IntegrationID string
	Processor     InboundProcessor
	Client        *Client
	Commands      commandSupport
	Enabled       bool
	BotUserID     string
	BotUsername   string
	Logger        zerolog.Logger
}

// NewIngress creates a Mattermost websocket ingress carrier.
func NewIngress(params IngressParams) *Ingress {
	return &Ingress{
		integrationID: params.IntegrationID,
		processor:     params.Processor,
		client:        params.Client,
		commands:      params.Commands,
		enabled:       params.Enabled,
		botUserID:     strings.TrimSpace(params.BotUserID),
		botUsername:   strings.TrimSpace(params.BotUsername),
		logger:        params.Logger.With().Str("component", "balda.channel.mattermost.ingress").Logger(),
		processSem:    make(chan struct{}, websocketMaxConcurrentTasks),
	}
}

// Start begins streaming events until Stop is called.
func (s *Ingress) Start(ctx context.Context) error { return s.onStart(ctx) }

// Stop closes the websocket and drains in-flight processing.
func (s *Ingress) Stop(ctx context.Context) error { return s.onStop(ctx) }

func (s *Ingress) onStart(ctx context.Context) error {
	if !s.enabled {
		s.logger.Info().Msg("mattermost ingress disabled; skipping start")
		return nil
	}
	if s.client == nil {
		return fmt.Errorf("mattermost ingress requires a client")
	}
	if s.processor == nil {
		return fmt.Errorf("mattermost ingress requires an inbound processor")
	}
	if strings.TrimSpace(s.botUserID) == "" {
		return fmt.Errorf("mattermost ingress requires a bot user id")
	}
	if strings.TrimSpace(s.botUsername) == "" {
		return fmt.Errorf("mattermost ingress requires a bot username")
	}
	if err := s.client.ValidateIdentity(ctx, s.botUserID, s.botUsername); err != nil {
		return err
	}
	if s.processSem == nil {
		s.processSem = make(chan struct{}, websocketMaxConcurrentTasks)
	}

	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return nil // already running
	}
	runCtx, cancel := context.WithCancel(context.Background())
	processCtx, processCancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.processCancel = processCancel
	s.done = make(chan struct{})
	s.stopped = false
	done := s.done
	s.mu.Unlock()

	go func() {
		defer close(done)
		s.run(runCtx, processCtx, nil)
	}()
	return nil
}

func (s *Ingress) onStop(ctx context.Context) error {
	s.mu.Lock()
	if s.cancel == nil {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancel
	processCancel := s.processCancel
	conn := s.conn
	done := s.done
	s.cancel = nil
	s.processCancel = nil
	s.stopped = true
	s.mu.Unlock()

	cancel()
	if conn != nil {
		_ = conn.Close()
	}

	// The producer owns processWG.Add. Stop it before waiting on the group;
	// waiting concurrently with a producer that can still Add is invalid.
	if err := s.waitForProducer(ctx, done); err != nil {
		processCancel()
		return err
	}
	err := s.waitForProcessing(ctx)
	processCancel()
	return err
}

func (s *Ingress) waitForProducer(ctx context.Context, done <-chan struct{}) error {
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for mattermost ingress producer shutdown: %w", ctx.Err())
	}
}

func (s *Ingress) waitForProcessing(ctx context.Context) error {
	waitDone := make(chan struct{})
	go func() {
		s.processWG.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for mattermost ingress processing: %w", ctx.Err())
	}
}

// OpenReceiver establishes the first socket before reporting readiness.
// Cancellation stops reads and reconnects. Accepted posts drain before done.
func (s *Ingress) OpenReceiver(ctx context.Context, ready <-chan struct{}) (<-chan struct{}, error) {
	conn, err := s.dial(ctx)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			_ = conn.Close()
			return
		case <-ready:
		}
		s.run(ctx, context.WithoutCancel(ctx), conn)
		s.processWG.Wait()
	}()
	return done, nil
}

// run keeps a websocket connection alive across drops until the context ends.
func (s *Ingress) run(ctx, processCtx context.Context, conn *websocket.Conn) {
	for {
		var err error
		if conn == nil && ctx.Err() == nil {
			conn, err = s.dial(ctx)
		}
		if conn != nil {
			err = s.stream(ctx, processCtx, conn)
			conn = nil
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.logger.Warn().Err(err).Msg("mattermost websocket stream ended; reconnecting")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(websocketReconnectBackoff):
		}
	}
}

func (s *Ingress) dial(ctx context.Context) (*websocket.Conn, error) {
	endpoint, err := s.client.WebSocketURL()
	if err != nil {
		return nil, err
	}
	dialer := &websocket.Dialer{HandshakeTimeout: websocketHandshakeTimeout}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+strings.TrimSpace(tokenOf(s.client)))

	conn, resp, err := dialer.DialContext(ctx, endpoint, header)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		s.logger.Warn().
			Err(err).
			Str("url", endpoint).
			Int("http_status", status).
			Msg("dial mattermost websocket failed")
		return nil, fmt.Errorf("dial mattermost websocket: %w", err)
	}
	conn.SetReadLimit(websocketReadLimit)
	s.logger.Info().Str("url", endpoint).Msg("mattermost websocket connected")
	return conn, nil
}

func (s *Ingress) stream(ctx, processCtx context.Context, conn *websocket.Conn) error {
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	s.mu.Lock()
	s.conn = conn
	s.seq = 0
	s.mu.Unlock()

	// Authentication happens via the Authorization: Bearer header on the dial.
	// Sending an authentication_challenge frame on an already-authenticated
	// connection makes Mattermost re-initialise the session for this socket and
	// it silently stops delivering posted events on it, so no challenge is sent.
	return s.readLoop(ctx, processCtx, conn)
}

func (s *Ingress) readLoop(ctx, processCtx context.Context, conn *websocket.Conn) error {
	pingTicker := time.NewTicker(websocketPingInterval)
	defer pingTicker.Stop()

	type readResult struct {
		messageType int
		payload     []byte
		err         error
	}
	frames := make(chan readResult, 1)

	// Dedicated reader goroutine: a blocking ReadMessage cannot be interrupted
	// by context cancellation, so Stop closes the conn and this goroutine exits
	// with an error.
	go func() {
		for {
			messageType, payload, err := conn.ReadMessage()
			select {
			case frames <- readResult{messageType: messageType, payload: payload, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-pingTicker.C:
			if err := s.writeEvent(conn, websocketActionPing, nil); err != nil {
				return fmt.Errorf("send mattermost websocket ping: %w", err)
			}
		case frame := <-frames:
			if frame.err != nil {
				if errors.Is(frame.err, websocket.ErrCloseSent) || ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("read mattermost websocket frame: %w", frame.err)
			}
			s.logger.Debug().
				Int("message_type", frame.messageType).
				Int("payload_bytes", len(frame.payload)).
				Msg("mattermost websocket frame received")
			if frame.messageType != websocket.TextMessage {
				continue
			}
			s.handleFrameForProcessing(ctx, processCtx, frame.payload)
		}
	}
}

// nextSeq returns the next outgoing websocket sequence number.
//
// Mattermost validates seq on every client frame and rejects an invalid one with
// api.web_socket_router.bad_seq.app_error, after which it silently stops pushing
// events to the socket. The counter therefore has to start above zero and grow
// monotonically for the lifetime of the connection.
func (s *Ingress) nextSeq() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	return s.seq
}

// writeEvent sends a client frame with the required seq field.
func (s *Ingress) writeEvent(conn *websocket.Conn, action string, data any) error {
	frame := map[string]any{"seq": s.nextSeq(), "action": action}
	if data != nil {
		frame["data"] = data
	}
	return conn.WriteJSON(frame)
}

func (s *Ingress) handleFrame(ctx context.Context, payload []byte) {
	s.handleFrameForProcessing(ctx, ctx, payload)
}

func (s *Ingress) handleFrameForProcessing(ctx, processCtx context.Context, payload []byte) {
	if ctx.Err() != nil {
		return
	}
	var event WebSocketEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		s.logger.Debug().Err(err).Msg("ignoring undecodable mattermost websocket frame")
		return
	}
	if event.Status == "FAIL" {
		s.logger.Warn().Str("event", event.Event).Str("status", event.Status).Int("data_bytes", len(event.Data)).Msg("mattermost rejected a client websocket frame")
		return
	}
	s.logger.Debug().Str("event", event.Event).Msg("mattermost websocket event decoded")
	switch event.Event {
	case eventPosted:
		s.dispatchPosted(ctx, processCtx, event)
	case eventPostEdited, eventPostDeleted:
		// Edits and deletes are intentionally ignored: Balda acts on the
		// original instruction and does not retroactively rewrite its answer.
		s.logger.Debug().Str("event", event.Event).Msg("ignoring mattermost post mutation")
	default:
		// hello, status_change, typing, reaction, channel_viewed and the rest
		// are not part of the Balda contract.
	}
}

func (s *Ingress) dispatchPosted(ctx, processCtx context.Context, event WebSocketEvent) {
	var data PostedData
	if err := json.Unmarshal(event.Data, &data); err != nil {
		s.logger.Debug().Err(err).Msg("ignoring mattermost posted event with undecodable data")
		return
	}
	postID := strings.TrimSpace(data.Post)
	if postID == "" {
		s.logger.Debug().Msg("dropping posted event: empty post id")
		return
	}
	var post Post
	if err := json.Unmarshal([]byte(postID), &post); err != nil {
		s.logger.Debug().Err(err).Msg("ignoring mattermost posted event with undecodable post")
		return
	}
	if strings.TrimSpace(post.ChannelID) == "" {
		post.ChannelID = strings.TrimSpace(event.Broadcast.ChannelID)
	}
	if IsBotEcho(post, s.botUserID) {
		s.logger.Debug().Str("post_id", post.ID).Str("post_user_id", post.UserID).Msg("dropping posted event: bot echo")
		return
	}
	if IsSystemPost(post) {
		s.logger.Debug().Str("post_id", post.ID).Str("post_type", post.Type).Msg("dropping posted event: system post")
		return
	}
	if IsDeletedPost(post) {
		s.logger.Debug().Str("post_id", post.ID).Msg("dropping posted event: deleted post")
		return
	}
	s.logger.Debug().
		Str("post_id", post.ID).
		Str("channel_id", post.ChannelID).
		Str("post_user_id", post.UserID).
		Int("message_bytes", len(post.Message)).
		Msg("mattermost posted event accepted")

	release, ok := s.acquireSlotForDispatch(ctx)
	if !ok {
		if ctx.Err() == nil {
			s.logger.Warn().Str("post_id", post.ID).Msg("mattermost ingress stopped before dispatching post")
		}
		return
	}
	s.processWG.Add(1)
	go func() {
		defer func() { release(); s.processWG.Done() }()
		s.processPosted(processCtx, data, post)
	}()
}

func (s *Ingress) processPosted(ctx context.Context, data PostedData, post Post) {
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logger.Error().
				Interface("panic", recovered).
				Str("post_id", post.ID).
				Msg("mattermost posted event processing panic recovered")
		}
	}()

	channel := Channel{
		ID:     strings.TrimSpace(post.ChannelID),
		Type:   strings.TrimSpace(data.ChannelType),
		TeamID: strings.TrimSpace(data.TeamID),
	}
	locator := LocatorForPost(channel, post)
	locator.IntegrationID = s.integrationID
	direct := IsDirectChannelType(channel.Type)
	text := strings.TrimSpace(post.Message)
	if !direct {
		// New channel-level messages must address Balda explicitly. Replies
		// already inside a thread are part of that conversation, including
		// short answers to a question such as "2" or "allow".
		if strings.TrimSpace(post.RootID) == "" && !MentionsBot(text, s.botUsername) {
			s.logger.Debug().
				Str("post_id", post.ID).
				Str("bot_username", s.botUsername).
				Bool("bot_username_empty", s.botUsername == "").
				Int("message_bytes", len(text)).
				Msg("dropping posted event: bot not mentioned")
			return
		}
		if strings.TrimSpace(post.RootID) != "" && !MentionsBot(text, s.botUsername) {
			thread, err := s.lookupThread(ctx, post.RootID)
			if err != nil {
				s.logger.Warn().Err(err).Str("root_id", post.RootID).Msg("dropping Mattermost thread reply because thread membership could not be verified")
				return
			}
			if !threadContainsBot(thread, s.botUserID) {
				s.logger.Debug().Str("root_id", post.RootID).Msg("dropping Mattermost reply to a thread without a bot post")
				return
			}
		}
		text = StripMention(text, s.botUsername)
	}
	if text == "" {
		s.logger.Debug().Str("post_id", post.ID).Msg("dropping posted event: empty text after mention strip")
		return
	}
	s.logger.Info().
		Str("post_id", post.ID).
		Str("channel_id", post.ChannelID).
		Bool("direct", direct).
		Int("text_bytes", len(text)).
		Msg("mattermost post accepted for processing")

	if name, args, ok := ParseCommand(text); ok {
		if s.commands == nil || !s.commands.Supports(ChannelType, name) {
			if s.processor != nil {
				s.processCommandWithRetry(ctx, post.ID, func() error {
					return s.processor.HandleUnsupportedCommand(ctx, InboundCommand{
						Locator:   locator,
						MessageID: ParsePostID(post.ID),
						PostID:    post.ID,
						SenderID:  post.UserID,
						Command:   name,
						Args:      args,
						Direct:    direct,
					})
				})
			}
			return
		}
		if s.processor != nil {
			s.processCommandWithRetry(ctx, post.ID, func() error {
				var original *chatarchivecmd.Input
				if name == commandSkill {
					original = originalMattermostInput(locator, post, strings.TrimSpace(data.SenderName), postTime(post))
				}
				return s.processor.HandleCommand(ctx, InboundCommand{
					OriginalInput: original,
					Locator:       locator,
					MessageID:     ParsePostID(post.ID),
					PostID:        post.ID,
					SenderID:      post.UserID,
					Command:       name,
					Args:          args,
					Direct:        direct,
				})
			})
		}
		return
	}

	if s.processor == nil {
		return
	}
	original := originalMattermostInput(locator, post, strings.TrimSpace(data.SenderName), postTime(post))
	original.Location.Title = data.ChannelDisplayName
	s.processInboundWithRetry(ctx, post.ID, InboundMessage{
		OriginalInput:     original,
		Locator:           locator,
		MessageID:         ParsePostID(post.ID),
		PostID:            post.ID,
		RootID:            post.RootID,
		SenderID:          post.UserID,
		SenderName:        strings.TrimSpace(data.SenderName),
		Text:              text,
		Direct:            direct,
		ReceivedAt:        postTime(post),
		ProviderCreatedAt: providerPostTime(post),
	})
}

func (s *Ingress) lookupThread(ctx context.Context, rootID string) (PostThread, error) {
	if s.threadLookup != nil {
		return s.threadLookup(ctx, rootID)
	}
	return s.client.GetPostThread(ctx, rootID)
}

func (s *Ingress) processCommandWithRetry(ctx context.Context, postID string, process func() error) {
	for attempt := 1; attempt <= websocketProcessMaxAttempts; attempt++ {
		if err := process(); err == nil {
			return
		} else if attempt == websocketProcessMaxAttempts {
			s.logger.Warn().Err(err).Int("attempts", attempt).Str("post_id", postID).Msg("mattermost command retry budget exhausted")
			return
		}
		timer := time.NewTimer(time.Duration(attempt) * websocketProcessRetryBackoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return
		}
	}
}

func threadContainsBot(thread PostThread, botUserID string) bool {
	botUserID = strings.TrimSpace(botUserID)
	if botUserID == "" {
		return false
	}
	for _, post := range thread.Posts {
		if strings.TrimSpace(post.UserID) == botUserID {
			return true
		}
	}
	return false
}

func (s *Ingress) processInboundWithRetry(ctx context.Context, postID string, message InboundMessage) {
	for attempt := 1; attempt <= websocketProcessMaxAttempts; attempt++ {
		settlement, err := s.processor.ProcessInbound(ctx, message)
		if settlement.Outcome != turncmd.InboundRetry {
			if err != nil {
				s.logger.Warn().Err(err).Str("post_id", postID).Msg("mattermost inbound processing failed")
			}
			return
		}
		if attempt == websocketProcessMaxAttempts {
			s.logger.Warn().Err(err).Int("attempts", attempt).Str("post_id", postID).Msg("mattermost inbound retry budget exhausted")
			s.notifyInboundFailure(ctx, postID, message)
			return
		}
		timer := time.NewTimer(time.Duration(attempt) * websocketProcessRetryBackoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return
		}
	}
}

func (s *Ingress) notifyInboundFailure(ctx context.Context, postID string, message InboundMessage) {
	if s.client == nil {
		return
	}
	address, ok, err := DecodeLocator(message.Locator)
	if err != nil || !ok {
		return
	}
	root := message.RootID
	if root == "" {
		root = postID
	}
	digest := sha256.Sum256([]byte("balda-ingress-failure/" + message.Locator.ScopedKey(postID)))
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = s.client.createPost(callCtx, address.ChannelID, root, "Command receipt could not be confirmed. Check the task status before submitting another request.", hex.EncodeToString(digest[:13]))
	if err != nil {
		s.logger.Error().Err(err).Str("post_id", postID).Msg("failed to deliver ingress failure")
	}
}

func (s *Ingress) acquireSlot() (func(), bool) {
	if s.processSem == nil {
		return func() {}, true
	}
	select {
	case s.processSem <- struct{}{}:
		return func() { <-s.processSem }, true
	default:
		return nil, false
	}
}

// acquireSlotForDispatch applies backpressure to the websocket reader instead
// of dropping a user message when all processing slots are occupied. The
// reader's context lets shutdown interrupt the wait cleanly.
func (s *Ingress) acquireSlotForDispatch(ctx context.Context) (func(), bool) {
	if s.processSem == nil {
		return func() {}, true
	}
	select {
	case s.processSem <- struct{}{}:
		if ctx.Err() != nil {
			<-s.processSem
			return nil, false
		}
		return func() { <-s.processSem }, true
	case <-ctx.Done():
		return nil, false
	}
}

// postTime converts a Mattermost millisecond timestamp to a time. Falls back to
// now when the provider omits it.
func postTime(post Post) time.Time {
	if post.CreateAt > 0 {
		return providerPostTime(post)
	}
	return time.Now().UTC()
}

// tokenOf reaches the configured token for the websocket handshake. The websocket
// endpoint authenticates via a header or an auth-challenge frame, both of which
// need the raw token.
func tokenOf(client *Client) string {
	if client == nil {
		return ""
	}
	return client.token
}

// Ensure the ingress satisfies the lifecycle stage shape used by the
// composition root (Start/Stop with context).
var _ interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
} = (*Ingress)(nil)

// InboundSettlementOutcome exposes the neutral outcome type for callers that
// build settlement values while wiring the processor.
func InboundSettlementOutcome() turncmd.InboundOutcome { return turncmd.InboundTerminal }

// providerPostTime never substitutes a timestamp from the local clock.
func providerPostTime(post Post) time.Time {
	if post.CreateAt <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(post.CreateAt).UTC()
}
