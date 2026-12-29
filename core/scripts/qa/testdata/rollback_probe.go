// Compiled against the old checkout to produce a genuine pre-upgrade envelope.
// Runs only in the isolated rollback test network.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	switch os.Args[1] {
	case "serve":
		serve()
	case "queue":
		queue()
	case "probe":
		probe(os.Args[2], os.Args[3])
	case "sent":
		data, err := os.ReadFile("/data/sent")
		if err != nil || string(data) != "original\n" {
			log.Fatalf("expected exactly one report for the original account, got %q", data)
		}
	}
}

func serve() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	js, err := server.NewServer(&server.Options{Host: "0.0.0.0", Port: 4222, NoLog: true, NoSigs: true, JetStream: true, StoreDir: "/data/jetstream", SyncAlways: true})
	check(err)
	go js.Start()
	if !js.ReadyForConnections(10 * time.Second) {
		log.Fatal("JetStream not ready")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"result":"success","user_id":11,"email":"bot@example.test","full_name":"QA bot","is_active":true,"is_bot":true}`)
	})
	mux.HandleFunc("POST /api/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		name, key, ok := r.BasicAuth()
		result := "wrong"
		if ok && name == "bot@example.test" && key == "qa-override" && r.FormValue("to") == "[42]" && r.FormValue("content") == "rollback-report" {
			result = "original"
		}
		f, err := os.OpenFile("/data/sent", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		check(err)
		_, err = fmt.Fprintln(f, result)
		check(err)
		check(f.Close())
		fmt.Fprint(w, `{"result":"success","id":91}`)
	})
	h := http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := h.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	check(h.Close())
	js.Shutdown()
	js.WaitForShutdown()
}

func queue() {
	nc, err := nats.Connect("nats://127.0.0.1:4222")
	check(err)
	defer nc.Close()
	js, err := jetstream.New(nc)
	check(err)
	loc := zulip.NewDMLocator(42)
	env, err := deliverycmd.AgentReplyEnvelopeWithSettlement("qa-job", actorlayer.ActorAddress{Target: actorcmd.ActorTypeSession, Key: loc.SessionID}, loc, deliverycmd.SettlementBypass, "rollback-report", "final")
	check(err)
	data, err := actorlayer.EncodeEnvelope(env)
	check(err)
	msg := nats.NewMsg(actorcmd.SubjectCommandDelivery)
	msg.Data = []byte(data)
	for key, value := range actorcmd.EnvelopeHeaders(env) {
		msg.Header.Set(key, value)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ack, err := js.PublishMsg(ctx, msg)
	check(err)
	fmt.Println("queued", ack.Stream, ack.Sequence)
}

func probe(route, expected string) {
	client := http.Client{Timeout: 2 * time.Second}
	body := `{"token":"qa-callback","bot_email":"bot@example.test","message":{"type":"private","sender_id":11,"sender_email":"bot@example.test"}}`
	var status int
	for range 35 {
		resp, err := client.Post("http://core:8095/balda/gateway/zulip/"+route, "application/json", strings.NewReader(body))
		if err == nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
			if fmt.Sprint(status) == expected {
				fmt.Println(route, status)
				return
			}
		}
		time.Sleep(400 * time.Millisecond)
	}
	log.Fatalf("route %s got %d, want %s", route, status, expected)
}
