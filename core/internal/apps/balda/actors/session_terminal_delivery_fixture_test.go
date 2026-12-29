package actors

import (
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/go-actorlayer"
)

var errTerminalIterator = errors.New("session model is not supported credential=SYNTHETIC_SECRET")

func terminalNotices(t *testing.T, bus *recordingHandlerCommandBus) []actorlayer.Envelope {
	t.Helper()
	var notices []actorlayer.Envelope
	for _, command := range bus.commands {
		var payload deliverycmd.Payload
		if err := actorlayer.UnmarshalPayload(command.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Settlement == deliverycmd.SettlementOutbox && payload.Text == terminalFailureMessage {
			notices = append(notices, command)
		}
	}
	return notices
}
