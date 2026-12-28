package actors

import (
	"context"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

const testTelegramUserID101 = "tg-101"

type cancelSessionCall struct {
	SessionID   string
	ClearQueued bool
}

type fakeTurnDispatcher struct {
	commands     []actorlayer.Envelope
	cancelCalls  []cancelSessionCall
	enqueueCalls []TurnTask
}

func (f *fakeTurnDispatcher) Enqueue(_ context.Context, task TurnTask) (<-chan error, int, error) {
	f.enqueueCalls = append(f.enqueueCalls, task)
	return make(chan error), 0, nil
}

func (f *fakeTurnDispatcher) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	f.commands = append(f.commands, env)
	return &actortransport.DispatchReceipt{
		Stream:   baldaexecution.DefaultCommandStream,
		Sequence: uint64(len(f.commands)),
		Subject:  baldaexecution.SubjectForEnvelope(env),
		MsgID:    actorlayer.DedupeKeyOrID(env),
	}, nil
}

func (*fakeTurnDispatcher) PublishEvent(context.Context, string, actorlayer.Envelope) error {
	return nil
}

func (f *fakeTurnDispatcher) CancelSession(locator session.SessionLocator, clearQueued bool) (bool, int, error) {
	f.cancelCalls = append(f.cancelCalls, cancelSessionCall{
		SessionID:   locator.SessionID,
		ClearQueued: clearQueued,
	})
	return false, 0, nil
}

type recordingHandlerCommandBus struct {
	commands      []actorlayer.Envelope
	commandErrs   []error
	eventSubjects []string
	eventEnvs     []actorlayer.Envelope
	eventErrs     []error
}

func (b *recordingHandlerCommandBus) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	if len(b.commandErrs) > 0 {
		err := b.commandErrs[0]
		b.commandErrs = b.commandErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	b.commands = append(b.commands, env)
	return &actortransport.DispatchReceipt{Stream: baldaexecution.DefaultCommandStream, Sequence: uint64(len(b.commands)), Subject: baldaexecution.SubjectForEnvelope(env), MsgID: actorlayer.DedupeKeyOrID(env)}, nil
}

func (b *recordingHandlerCommandBus) PublishEvent(_ context.Context, subject string, env actorlayer.Envelope) error {
	b.eventSubjects = append(b.eventSubjects, subject)
	b.eventEnvs = append(b.eventEnvs, env)
	if len(b.eventErrs) > 0 {
		err := b.eventErrs[0]
		b.eventErrs = b.eventErrs[1:]
		return err
	}
	return nil
}

type fakeBaldaRestoreSessionStore struct {
	record         baldastate.SessionRecord
	foundByAddress bool
	lastUpsert     baldastate.SessionRecord
}

func (f *fakeBaldaRestoreSessionStore) Upsert(_ context.Context, record baldastate.SessionRecord) error {
	f.lastUpsert = record
	f.record = record
	f.foundByAddress = true
	return nil
}

func (f *fakeBaldaRestoreSessionStore) GetByAddress(_ context.Context, _ string, channelType, addressKey string) (baldastate.SessionRecord, bool, error) {
	if !f.foundByAddress {
		return baldastate.SessionRecord{}, false, nil
	}
	if f.record.ChannelType != channelType || f.record.AddressKey != addressKey {
		return baldastate.SessionRecord{}, false, nil
	}
	return f.record, true, nil
}

func (f *fakeBaldaRestoreSessionStore) GetBySessionID(_ context.Context, sessionID string) (baldastate.SessionRecord, bool, error) {
	if !f.foundByAddress || f.record.SessionID != sessionID {
		return baldastate.SessionRecord{}, false, nil
	}
	return f.record, true, nil
}

func (*fakeBaldaRestoreSessionStore) DeleteBySessionID(context.Context, string) error {
	return nil
}

func (f *fakeBaldaRestoreSessionStore) List(context.Context) ([]baldastate.SessionRecord, error) {
	if !f.foundByAddress {
		return nil, nil
	}
	return []baldastate.SessionRecord{f.record}, nil
}
