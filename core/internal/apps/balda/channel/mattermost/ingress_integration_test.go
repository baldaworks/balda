//go:build integration

package mattermost

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWriteEventAlwaysIncludesSeqAndAction(t *testing.T) {
	// This is the regression guard for the "bad_seq" defect: Mattermost stops
	// pushing events (without closing the socket) if any client frame omits seq.
	upgrader := websocket.Upgrader{}
	received := make(chan map[string]any, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			var frame map[string]any
			if err := conn.ReadJSON(&frame); err != nil {
				return
			}
			received <- frame
		}
	}))
	t.Cleanup(server.Close)

	client, _, err := websocket.DefaultDialer.Dial(wsURL(server.URL), nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	ingress := newTestIngress(nil, "bot-1", "balda")
	if err := ingress.writeEvent(client, websocketActionPing, nil); err != nil {
		t.Fatalf("writeEvent(ping) error = %v", err)
	}
	if err := ingress.writeEvent(client, "custom_action", map[string]string{"k": "v"}); err != nil {
		t.Fatalf("writeEvent(custom) error = %v", err)
	}

	var previous float64
	for i := 0; i < 2; i++ {
		select {
		case frame := <-received:
			seq, ok := frame["seq"].(float64)
			if !ok {
				t.Fatalf("frame %d has no numeric seq field: %+v", i, frame)
			}
			if seq <= previous {
				t.Fatalf("frame %d seq = %v, want it greater than %v", i, seq, previous)
			}
			previous = seq
			if _, ok := frame["action"].(string); !ok {
				t.Fatalf("frame %d has no action field: %+v", i, frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d of 2 frames arrived; writeEvent must always emit seq", i)
		}
	}
}

func wsURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}
