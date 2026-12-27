// The ACP peer runs in a separate process. Keep it independent of Balda so
// short startup budgets exercise the protocol without loading the application twice.
package main

import (
	"encoding/json"
	"os"
	"strings"
	"time"
)

type startupTrace struct {
	At     time.Time `json:"at"`
	Method string    `json:"method"`
	PID    int       `json:"pid,omitempty"`
	Args   []string  `json:"args,omitempty"`
}

func main() {
	if len(os.Args) != 5 || os.Args[1] != "--" {
		os.Exit(2)
	}
	mode, path := os.Args[2], os.Args[3]
	trace, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		os.Exit(2)
	}
	log := json.NewEncoder(trace)
	if err := log.Encode(startupTrace{At: time.Now().UTC(), Method: "launch", PID: os.Getpid(), Args: os.Args[1:]}); err != nil {
		os.Exit(2)
	}
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := decoder.Decode(&req); err != nil {
			os.Exit(0)
		}
		if err := log.Encode(startupTrace{At: time.Now().UTC(), Method: req.Method}); err != nil {
			os.Exit(2)
		}
		var result any
		switch req.Method {
		case "initialize":
			if mode == "hang-initialize" {
				for {
					time.Sleep(time.Hour)
				}
			}
			delay := time.Duration(0)
			if !strings.HasPrefix(mode, "hang-") {
				var err error
				delay, err = time.ParseDuration(mode)
				if err != nil {
					os.Exit(2)
				}
			}
			time.Sleep(delay)
			result = map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}}}
		case "session/new", "session/resume":
			if mode == "hang-"+req.Method {
				for {
					time.Sleep(time.Hour)
				}
			}
			result = map[string]any{"sessionId": "fixture-session"}
		case "session/prompt":
			if mode == "hang-session/resume" {
				if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "session not found"}}); err != nil {
					os.Exit(2)
				}
				continue
			}
			if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "fixture-session", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "native ACP response"}}}}); err != nil {
				os.Exit(2)
			}
			result = map[string]any{"stopReason": "end_turn"}
		default:
			continue
		}
		if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			os.Exit(2)
		}
	}
}
