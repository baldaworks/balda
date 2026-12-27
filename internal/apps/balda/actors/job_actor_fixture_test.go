package actors

import (
	"encoding/json"
	"testing"

	"github.com/baldaworks/go-actorlayer"
)

func lastPublishedCommandTo(t *testing.T, bus *recordingHandlerCommandBus, target string, key string) actorlayer.Envelope {
	t.Helper()
	for i := len(bus.commands) - 1; i >= 0; i-- {
		env := bus.commands[i]
		if env.To.Target == target && env.To.Key == key {
			return env
		}
	}
	data, _ := json.MarshalIndent(bus.commands, "", "  ")
	t.Fatalf("no published command to %s:%s; published=%s", target, key, string(data))
	return actorlayer.Envelope{}
}
