//go:build integration

package scheduledjobs

import (
	"context"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

const testLocatorTopicSessionID = "tg--1002667079342-8939"

type recordingHandlerCommandBus struct {
	commands       []actorlayer.Envelope
	commandErrs    []error
	beforeDispatch func()
	onDispatch     func()
}

func (b *recordingHandlerCommandBus) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	if b.beforeDispatch != nil {
		b.beforeDispatch()
	}
	if len(b.commandErrs) > 0 {
		err := b.commandErrs[0]
		b.commandErrs = b.commandErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	b.commands = append(b.commands, env)
	if b.onDispatch != nil {
		b.onDispatch()
	}
	return &actortransport.DispatchReceipt{
		Stream:   baldaexecution.DefaultCommandStream,
		Sequence: uint64(len(b.commands)),
		Subject:  baldaexecution.SubjectForEnvelope(env),
		MsgID:    actorlayer.DedupeKeyOrID(env),
	}, nil
}

func (b *recordingHandlerCommandBus) PublishEvent(_ context.Context, _ string, _ actorlayer.Envelope) error {
	return nil
}
