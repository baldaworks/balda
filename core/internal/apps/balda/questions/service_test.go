//go:build unit || (!integration && !e2e)

package questions

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/rs/zerolog"
)

type fakeStore struct {
	record     baldastate.QuestionRecord
	replyMatch baldastate.QuestionRecord
}

type fakeScheduledStore struct {
	record baldastate.ScheduledJobRecord
}

type fakeSessionDispatcher struct{}

func (fakeSessionDispatcher) Dispatch(_ context.Context, _ actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	return &actortransport.DispatchReceipt{}, nil
}

func (f *fakeScheduledStore) Upsert(_ context.Context, record baldastate.ScheduledJobRecord) error {
	f.record = record
	return nil
}

func (f *fakeStore) CreatePendingQuestion(_ context.Context, record baldastate.QuestionRecord) error {
	f.record = record
	return nil
}
func (f *fakeStore) BindQuestionDeliveryRef(_ context.Context, questionID string, ref questioncmd.DeliveryRef) error {
	f.record.QuestionID = questionID
	f.record.Provider = ref.Provider
	f.record.ConversationKey = ref.ConversationKey
	f.record.ProviderMessageID = ref.ProviderMessageID
	f.record.ProviderCreatedAt = ref.ProviderCreatedAt
	f.record.ControlHandle = ref.ControlHandle
	return nil
}
func (f *fakeStore) GetQuestionByID(_ context.Context, questionID string) (baldastate.QuestionRecord, bool, error) {
	return f.record, f.record.QuestionID == questionID, nil
}
func (f *fakeStore) GetQuestionByReplyRef(_ context.Context, provider, conversationKey, replyToMessageID string) (baldastate.QuestionRecord, bool, error) {
	if f.replyMatch.Provider == provider && f.replyMatch.ConversationKey == conversationKey && f.replyMatch.ProviderMessageID == replyToMessageID {
		return f.replyMatch, true, nil
	}
	return baldastate.QuestionRecord{}, false, nil
}
func (f *fakeStore) MarkQuestionAnswered(_ context.Context, questionID string, answer questioncmd.Answer) (baldastate.QuestionRecord, bool, error) {
	target := &f.replyMatch
	if target.QuestionID != questionID {
		target = &f.record
	}
	if target.QuestionID != questionID || target.Status != questioncmd.StatusPending {
		return baldastate.QuestionRecord{}, false, nil
	}
	target.Status = questioncmd.StatusAnswered
	target.AnswerContinuationPending, target.AnswerControlsPending = true, true
	target.AnswerJSON = mustJSON(answer)
	return *target, true, nil
}

func TestAnsweredReplyReplaysOnlyOriginalProviderMessage(t *testing.T) {
	for _, test := range []struct {
		name      string
		messageID string
		userID    string
		wantMatch bool
	}{
		{name: "original", messageID: "answer-1", userID: "user-1", wantMatch: true},
		{name: "later reply", messageID: "answer-2", userID: "user-1"},
		{name: "different responder", messageID: "answer-1", userID: "user-2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := selectableQuestionRecord()
			record.Status = questioncmd.StatusAnswered
			record.AnswerJSON = mustJSON(questioncmd.Answer{Text: "original answer", ProviderMsgID: "answer-1", AnsweredBy: questioncmd.UserRef{UserID: "user-1"}})
			service := New(&fakeStore{replyMatch: record}, nil, zerolog.Nop())
			result, err := service.ResolveReplyDetailed(t.Context(), questioncmd.InboundReply{Provider: record.Provider, ConversationKey: record.ConversationKey, ReplyToMessageID: record.ProviderMessageID, MessageID: test.messageID, User: questioncmd.UserRef{UserID: test.userID}})
			if err != nil || result.Matched != test.wantMatch || result.Settled != test.wantMatch {
				t.Fatalf("replay resolution = %+v, error = %v", result, err)
			}
		})
	}
}

type fakeControlPublisher struct {
	requests []ControlClearRequest
}

func (f *fakeControlPublisher) ClearQuestionControls(_ context.Context, request ControlClearRequest) error {
	f.requests = append(f.requests, request)
	return nil
}
func (f *fakeStore) MarkQuestionTimedOut(_ context.Context, questionID string, timedOutAt time.Time) (baldastate.QuestionRecord, bool, error) {
	if f.record.QuestionID != questionID {
		return baldastate.QuestionRecord{}, false, nil
	}
	f.record.Status = questioncmd.StatusTimedOut
	f.record.AnsweredAt = timedOutAt
	return f.record, true, nil
}

func (f *fakeStore) MarkQuestionFailed(_ context.Context, questionID string, failure questioncmd.Failure) (baldastate.QuestionRecord, bool, error) {
	if f.record.QuestionID != questionID {
		return baldastate.QuestionRecord{}, false, nil
	}
	if f.record.Status != questioncmd.StatusPending {
		return f.record, false, nil
	}
	f.record.Status = questioncmd.StatusFailed
	f.record.FailureJSON = mustJSON(failure)
	f.record.FailedAt = failure.FailedAt
	return f.record, true, nil
}

func TestServiceFailDeliverySettlesAndBuildsContinuation(t *testing.T) {
	store := &fakeStore{record: selectableQuestionRecord()}
	store.record.ResumeJSON = mustJSON(questioncmd.ResumeTarget{To: "permission:review-1"})
	service := New(store, nil, zerolog.Nop())
	failure := questioncmd.Failure{Code: "delivery_failed", Message: "ephemeral unavailable", FailedAt: time.Date(2026, 7, 16, 1, 0, 0, 0, time.UTC)}

	envelope, failed, err := service.FailDelivery(context.Background(), "question-1", failure)
	if err != nil {
		t.Fatalf("FailDelivery() error = %v", err)
	}
	if !failed || store.record.Status != questioncmd.StatusFailed {
		t.Fatalf("failed = %v record = %+v", failed, store.record)
	}
	if envelope.DedupeKey != "question:question-1:failed" {
		t.Fatalf("dedupe key = %q", envelope.DedupeKey)
	}
	var continuation questioncmd.FailedContinuation
	if err := actorlayer.UnmarshalPayload(envelope.Payload, &continuation); err != nil {
		t.Fatalf("decode continuation: %v", err)
	}
	if continuation.Failure.Code != "delivery_failed" || continuation.Resume.To != "permission:review-1" {
		t.Fatalf("continuation = %+v", continuation)
	}
}

func TestServiceAskCreatesPendingRecord(t *testing.T) {
	store := &fakeStore{}
	scheduled := &fakeScheduledStore{}
	svc := New(store, scheduled, zerolog.Nop())
	now := time.Date(2026, 7, 14, 5, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	record, err := svc.Ask(context.Background(), questioncmd.InteractionContext{
		SessionID:   "tg-1-0",
		ChannelKind: "telegram",
		Locator:     deliverycmd.Locator{SessionID: "tg-1-0", ChannelType: "telegram", AddressKey: "1:0", AddressJSON: `{"chat_id":1,"topic_id":0}`},
	}, questioncmd.ResumeTarget{To: "goalkeeper:job-1"}, questioncmd.Request{
		Prompt:  "continue?",
		Timeout: time.Minute,
	})
	if err != nil {
		t.Fatalf("Ask() error = %v", err)
	}
	if record.Status != questioncmd.StatusPending {
		t.Fatalf("status = %q, want pending", record.Status)
	}
	if record.ExpiresAt.IsZero() {
		t.Fatal("expires_at = zero, want timeout recorded")
	}
	if scheduled.record.JobID == "" {
		t.Fatal("scheduled timeout job = empty, want one-shot scheduled job")
	}
}

func TestServiceAskSessionAddsDefaultOptionToEmptyMetadata(t *testing.T) {
	store := &fakeStore{}
	svc := New(store, nil, zerolog.Nop())

	_, err := svc.AskSession(context.Background(), fakeSessionDispatcher{}, SessionRequest{
		Interaction: questioncmd.InteractionContext{
			SessionID:   "tg-1-0",
			ChannelKind: "telegram",
			Locator: deliverycmd.Locator{
				SessionID:   "tg-1-0",
				ChannelType: "telegram",
				AddressKey:  "1:0",
				AddressJSON: `{"chat_id":1,"topic_id":0}`,
			},
		},
		Resume:          questioncmd.ResumeTarget{To: "goalkeeper:job-1"},
		Prompt:          "continue?",
		Options:         []SessionOption{{ID: "allow", Label: "Allow"}},
		DefaultOptionID: "allow",
	})
	if err != nil {
		t.Fatalf("AskSession() error = %v", err)
	}

	var request questioncmd.Request
	if err := json.Unmarshal([]byte(store.record.RequestJSON), &request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if got := request.Metadata[metadataDefaultOptionID]; got != "allow" {
		t.Fatalf("default option metadata = %q, want allow", got)
	}
}

func TestServiceStartSessionReturnsWithoutWaitingForAnswer(t *testing.T) {
	store := &fakeStore{}
	svc := New(store, nil, zerolog.Nop())

	result, err := svc.StartSession(context.Background(), fakeSessionDispatcher{}, SessionRequest{
		Interaction: questioncmd.InteractionContext{
			SessionID:   "tg-1-0",
			ChannelKind: "telegram",
			Locator: deliverycmd.Locator{
				SessionID:   "tg-1-0",
				ChannelType: "telegram",
				AddressKey:  "1:0",
				AddressJSON: `{"chat_id":1,"topic_id":0}`,
			},
		},
		Resume:  questioncmd.ResumeTarget{To: "session:tg-1-0"},
		Prompt:  "continue?",
		Options: []SessionOption{{ID: "allow", Label: "Allow"}},
		Timeout: time.Minute,
	})
	if err != nil {
		t.Fatalf("StartSession() error = %v", err)
	}
	if result.QuestionID == "" || result.Source != "pending" || store.record.Status != questioncmd.StatusPending {
		t.Fatalf("StartSession() = %+v, record = %+v", result, store.record)
	}
}

func TestServiceResolveReplySettlesPendingQuestion(t *testing.T) {
	store := &fakeStore{
		replyMatch: baldastate.QuestionRecord{
			QuestionID:        "question-1",
			Status:            questioncmd.StatusPending,
			Provider:          "telegram",
			ConversationKey:   "1:0",
			ProviderMessageID: "42",
			InteractionJSON:   mustJSON(questioncmd.InteractionContext{SessionID: "tg-1-0", Locator: deliverycmd.Locator{SessionID: "tg-1-0"}}),
			ResumeJSON:        mustJSON(questioncmd.ResumeTarget{To: "permission:review-1"}),
		},
	}
	svc := New(store, nil, zerolog.Nop())
	record, ok, err := svc.ResolveReply(context.Background(), questioncmd.InboundReply{
		Provider:         "telegram",
		ConversationKey:  "1:0",
		ReplyToMessageID: "42",
		MessageID:        "43",
		Text:             "yes",
	})
	if err != nil {
		t.Fatalf("ResolveReply() error = %v", err)
	}
	if !ok {
		t.Fatal("ResolveReply() matched = false, want true")
	}
	if record.Status != questioncmd.StatusAnswered {
		t.Fatalf("status = %q, want answered", record.Status)
	}
}

func TestServiceResolveReplyRejectsDifferentRequester(t *testing.T) {
	store := &fakeStore{replyMatch: baldastate.QuestionRecord{
		QuestionID:        "question-1",
		Status:            questioncmd.StatusPending,
		Provider:          "telegram",
		ConversationKey:   "1:0",
		ProviderMessageID: "42",
		RequestJSON:       mustJSON(questioncmd.Request{Responder: questioncmd.ResponderRequester, AllowFreeText: true}),
		InteractionJSON:   mustJSON(questioncmd.InteractionContext{RequestedBy: questioncmd.UserRef{UserID: "tg-101"}}),
	}}
	result, err := New(store, nil, zerolog.Nop()).ResolveReplyDetailed(context.Background(), questioncmd.InboundReply{
		Provider:         "telegram",
		ConversationKey:  "1:0",
		ReplyToMessageID: "42",
		User:             questioncmd.UserRef{UserID: "tg-202"},
		Text:             "yes",
	})
	if err != nil {
		t.Fatalf("ResolveReplyDetailed() error = %v", err)
	}
	if !result.Matched || !result.Invalid || result.Settled {
		t.Fatalf("resolution = %+v, want matched invalid unsettled", result)
	}
	if store.replyMatch.Status != questioncmd.StatusPending {
		t.Fatalf("status = %q, want pending", store.replyMatch.Status)
	}
}

func TestServiceResolveReplyMapsOptionNumber(t *testing.T) {
	store := &fakeStore{replyMatch: baldastate.QuestionRecord{
		QuestionID:        "question-1",
		Status:            questioncmd.StatusPending,
		Provider:          "telegram",
		ConversationKey:   "1:0",
		ProviderMessageID: "42",
		InteractionJSON:   mustJSON(questioncmd.InteractionContext{SessionID: "tg-1-0", Locator: deliverycmd.Locator{SessionID: "tg-1-0"}}),
		ResumeJSON:        mustJSON(questioncmd.ResumeTarget{To: "permission:review-1"}),
		RequestJSON: mustJSON(questioncmd.Request{Options: []questioncmd.Option{
			{ID: "allow", Label: "Allow once"},
			{ID: "reject", Label: "Reject once"},
		}}),
	}}
	result, err := New(store, nil, zerolog.Nop()).ResolveReplyDetailed(context.Background(), questioncmd.InboundReply{
		Provider:         "telegram",
		ConversationKey:  "1:0",
		ReplyToMessageID: "42",
		Text:             "2",
	})
	if err != nil {
		t.Fatalf("ResolveReplyDetailed() error = %v", err)
	}
	if !result.Settled {
		t.Fatalf("resolution = %+v, want settled", result)
	}
	if result.Continuation.DedupeKey != "question:question-1:answered" {
		t.Fatalf("continuation dedupe key = %q", result.Continuation.DedupeKey)
	}
	var answer questioncmd.Answer
	if err := json.Unmarshal([]byte(result.Record.AnswerJSON), &answer); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	if answer.SelectedOption != "reject" {
		t.Fatalf("selected option = %q, want reject", answer.SelectedOption)
	}
}

func TestServiceResolveSelectionSettlesPersistedOptionAndClearsControls(t *testing.T) {
	store := &fakeStore{record: selectableQuestionRecord()}
	controls := &fakeControlPublisher{}
	service := New(store, nil, zerolog.Nop())
	service.SetControlPublisher(controls)

	result, err := service.ResolveSelectionDetailed(context.Background(), questioncmd.InboundSelection{
		Provider:          "telegram",
		SessionID:         "tg-1-0",
		ConversationKey:   "1:0",
		QuestionID:        "question-1",
		ProviderMessageID: "42",
		User:              questioncmd.UserRef{UserID: "tg-101"},
		OptionIndex:       2,
	})
	if err != nil {
		t.Fatalf("ResolveSelectionDetailed() error = %v", err)
	}
	if !result.Matched || !result.Settled || result.Invalid || result.Inactive {
		t.Fatalf("resolution = %+v, want matched settled", result)
	}
	var answer questioncmd.Answer
	if err := json.Unmarshal([]byte(result.Record.AnswerJSON), &answer); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	if answer.SelectedOption != "cancel" || answer.Text != "Cancel" {
		t.Fatalf("answer = %+v, want cancel selection", answer)
	}
	if len(controls.requests) != 0 {
		t.Fatalf("controls removed before durable admission: %+v", controls.requests)
	}
	if err := service.ConfirmAnswerAdmission(t.Context(), "question-1"); err != nil {
		t.Fatal(err)
	}
	if len(controls.requests) != 1 || controls.requests[0].QuestionID != "question-1" || controls.requests[0].ProviderMessageID != "42" || controls.requests[0].SelectionText != "Cancel" {
		t.Fatalf("control cleanup = %+v", controls.requests)
	}
}

func TestServiceResolveSelectionRejectsWrongRequesterAndContext(t *testing.T) {
	for _, test := range []struct {
		name      string
		selection questioncmd.InboundSelection
	}{
		{
			name: "requester",
			selection: questioncmd.InboundSelection{
				Provider: "telegram", SessionID: "tg-1-0", ConversationKey: "1:0", QuestionID: "question-1", ProviderMessageID: "42",
				User: questioncmd.UserRef{UserID: "tg-202"}, OptionIndex: 1,
			},
		},
		{
			name: "conversation",
			selection: questioncmd.InboundSelection{
				Provider: "telegram", SessionID: "tg-2-0", ConversationKey: "2:0", QuestionID: "question-1", ProviderMessageID: "42",
				User: questioncmd.UserRef{UserID: "tg-101"}, OptionIndex: 1,
			},
		},
		{
			name: "option index",
			selection: questioncmd.InboundSelection{
				Provider: "telegram", SessionID: "tg-1-0", ConversationKey: "1:0", QuestionID: "question-1", ProviderMessageID: "42",
				User: questioncmd.UserRef{UserID: "tg-101"}, OptionIndex: 99,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &fakeStore{record: selectableQuestionRecord()}
			result, err := New(store, nil, zerolog.Nop()).ResolveSelectionDetailed(context.Background(), test.selection)
			if err != nil {
				t.Fatalf("ResolveSelectionDetailed() error = %v", err)
			}
			if !result.Matched || !result.Invalid || result.Settled {
				t.Fatalf("resolution = %+v, want invalid unsettled", result)
			}
		})
	}
}

func TestServiceResolveSelectionReportsTimedOutAndRetriesCleanup(t *testing.T) {
	record := selectableQuestionRecord()
	record.Status = questioncmd.StatusTimedOut
	store := &fakeStore{record: record}
	controls := &fakeControlPublisher{}
	service := New(store, nil, zerolog.Nop())
	service.SetControlPublisher(controls)

	result, err := service.ResolveSelectionDetailed(context.Background(), questioncmd.InboundSelection{
		QuestionID: "question-1", SessionID: "tg-1-0", ConversationKey: "1:0", ProviderMessageID: "42", OptionIndex: 1,
	})
	if err != nil {
		t.Fatalf("ResolveSelectionDetailed() error = %v", err)
	}
	if !result.Matched || !result.Inactive || result.Settled {
		t.Fatalf("resolution = %+v, want inactive", result)
	}
	if len(controls.requests) != 1 {
		t.Fatalf("cleanup requests = %d, want 1", len(controls.requests))
	}
}

func TestServiceResolveSelectionReplaysSavedAnswer(t *testing.T) {
	record := selectableQuestionRecord()
	var request questioncmd.Request
	if err := json.Unmarshal([]byte(record.RequestJSON), &request); err != nil {
		t.Fatal(err)
	}
	request.Responder = questioncmd.ResponderAny
	record.RequestJSON = mustJSON(request)
	store := &fakeStore{record: record}
	selection := questioncmd.InboundSelection{Provider: "telegram", SessionID: "tg-1-0", ConversationKey: "1:0", QuestionID: "question-1", ProviderMessageID: "42", OptionIndex: 1, User: questioncmd.UserRef{UserID: "tg-101"}}
	original, err := New(store, nil, zerolog.Nop()).ResolveSelectionDetailed(t.Context(), selection)
	if err != nil || !original.Settled {
		t.Fatalf("settlement = %+v, error = %v", original, err)
	}
	answerJSON := store.record.AnswerJSON
	for _, test := range []struct {
		name       string
		mutate     func(*questioncmd.InboundSelection)
		wantReplay bool
	}{
		{name: "same selection", mutate: func(*questioncmd.InboundSelection) {}, wantReplay: true},
		{name: "same option by ID", mutate: func(in *questioncmd.InboundSelection) { in.OptionIndex = 0; in.OptionID = "allow" }, wantReplay: true},
		{name: "different option", mutate: func(in *questioncmd.InboundSelection) { in.OptionIndex = 2 }},
		{name: "different responder", mutate: func(in *questioncmd.InboundSelection) { in.User.UserID = "tg-202" }},
		{name: "different conversation", mutate: func(in *questioncmd.InboundSelection) { in.ConversationKey = "2:0" }},
		{name: "different prompt", mutate: func(in *questioncmd.InboundSelection) { in.ProviderMessageID = "99" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			in := selection
			test.mutate(&in)
			result, err := New(store, nil, zerolog.Nop()).ResolveSelectionDetailed(t.Context(), in)
			if err != nil || result.Settled != test.wantReplay {
				t.Fatalf("replay = %+v, error = %v", result, err)
			}
			if test.wantReplay && (result.Inactive || result.Continuation.ID != original.Continuation.ID || result.Continuation.DedupeKey != original.Continuation.DedupeKey || string(result.Continuation.Payload.Data) != string(original.Continuation.Payload.Data)) {
				t.Fatalf("replay changed continuation: %+v", result)
			}
			if store.record.AnswerJSON != answerJSON {
				t.Fatal("replay replaced the persisted answer")
			}
		})
	}
}

func TestServiceBindDeliveryCleansControlsIfSelectionWonDeliveryRace(t *testing.T) {
	record := selectableQuestionRecord()
	record.Status = questioncmd.StatusAnswered
	record.AnswerControlsPending = true
	record.Provider = ""
	record.ProviderMessageID = ""
	store := &fakeStore{record: record}
	controls := &fakeControlPublisher{}
	service := New(store, nil, zerolog.Nop())
	service.SetControlPublisher(controls)

	err := service.BindDelivery(context.Background(), "question-1", questioncmd.DeliveryRef{
		Provider: "telegram", ConversationKey: "1:0", ProviderMessageID: "42", ControlHandle: "telegram:message:delete",
	})
	if err != nil {
		t.Fatalf("BindDelivery() error = %v", err)
	}
	if len(controls.requests) != 1 || controls.requests[0].ProviderMessageID != "42" || controls.requests[0].ControlHandle != "telegram:message:delete" {
		t.Fatalf("cleanup requests = %+v", controls.requests)
	}
}

func TestServiceCompletedAnswerCleanupStaysCompleteOnDeliveryReplay(t *testing.T) {
	record := selectableQuestionRecord()
	record.Status = questioncmd.StatusAnswered
	store := &fakeStore{record: record}
	controls := &fakeControlPublisher{}
	service := New(store, nil, zerolog.Nop())
	service.SetControlPublisher(controls)
	ref := questioncmd.DeliveryRef{Provider: record.Provider, ConversationKey: record.ConversationKey, ProviderMessageID: record.ProviderMessageID, ControlHandle: record.ControlHandle}
	if err := service.BindDelivery(t.Context(), record.QuestionID, ref); err != nil {
		t.Fatal(err)
	}
	if err := service.ConfirmAnswerAdmission(t.Context(), record.QuestionID); err != nil {
		t.Fatal(err)
	}
	if len(controls.requests) != 0 {
		t.Fatalf("completed delivery replay resubmitted cleanup: %+v", controls.requests)
	}
}

func selectableQuestionRecord() baldastate.QuestionRecord {
	interaction := questioncmd.InteractionContext{
		SessionID:   "tg-1-0",
		ChannelKind: "telegram",
		Locator: deliverycmd.Locator{
			SessionID: "tg-1-0", ChannelType: "telegram", AddressKey: "1:0", AddressJSON: `{"chat_id":1,"topic_id":0}`,
		},
		RequestedBy: questioncmd.UserRef{UserID: "tg-101"},
	}
	return baldastate.QuestionRecord{
		QuestionID:        "question-1",
		SessionID:         "tg-1-0",
		Status:            questioncmd.StatusPending,
		Provider:          "telegram",
		ConversationKey:   "1:0",
		ProviderMessageID: "42",
		InteractionJSON:   mustJSON(interaction),
		ResumeJSON:        mustJSON(questioncmd.ResumeTarget{To: "permission:review-1"}),
		RequestJSON: mustJSON(questioncmd.Request{
			Responder: questioncmd.ResponderRequester,
			Options:   []questioncmd.Option{{ID: "allow", Label: "Allow"}, {ID: "cancel", Label: "Cancel"}},
		}),
	}
}

func (f *fakeStore) PendingQuestionAnswerIDs(_ context.Context, after string, limit int) ([]string, error) {
	var ids []string
	for _, record := range []baldastate.QuestionRecord{f.record, f.replyMatch} {
		if record.QuestionID > after && record.Status == questioncmd.StatusAnswered && (record.AnswerContinuationPending || record.AnswerControlsPending) {
			ids = append(ids, record.QuestionID)
		}
	}
	return ids, nil
}
func (f *fakeStore) MarkQuestionAnswerAdmitted(_ context.Context, id string) error {
	if f.record.QuestionID == id {
		f.record.AnswerContinuationPending = false
	}
	if f.replyMatch.QuestionID == id {
		f.replyMatch.AnswerContinuationPending = false
	}
	return nil
}
func (f *fakeStore) MarkQuestionAnswerControlsCleared(_ context.Context, id string, _ questioncmd.DeliveryRef) error {
	if f.record.QuestionID == id {
		f.record.AnswerControlsPending = false
	}
	if f.replyMatch.QuestionID == id {
		f.replyMatch.AnswerControlsPending = false
	}
	return nil
}

type failingAnswerArchive struct{}

func (failingAnswerArchive) BindQuestion(_ context.Context, i questioncmd.InteractionContext, _ questioncmd.ResumeTarget) (questioncmd.InteractionContext, error) {
	return i, nil
}
func (failingAnswerArchive) RecordAnswer(context.Context, questioncmd.InteractionContext, string, questioncmd.InboundReply) error {
	return errors.New("archive unavailable")
}

func TestReplyArchiveFailureLeavesQuestionPending(t *testing.T) {
	store := &fakeStore{replyMatch: baldastate.QuestionRecord{QuestionID: "q", Status: questioncmd.StatusPending, InteractionJSON: mustJSON(questioncmd.InteractionContext{SessionID: "s", ArchiveID: "epoch"}), ResumeJSON: mustJSON(questioncmd.ResumeTarget{To: "session:s"})}}
	svc := New(store, nil, zerolog.Nop())
	svc.SetArchive(failingAnswerArchive{})
	_, err := svc.ResolveReplyDetailed(t.Context(), questioncmd.InboundReply{MessageID: "inbound", Text: "answer"})
	if err == nil || store.replyMatch.Status != questioncmd.StatusPending {
		t.Fatalf("answer settled without archive: %+v,%v", store.replyMatch, err)
	}
}

func TestThreadReplyUsesProviderPublicationClock(t *testing.T) {
	localCreatedAt := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
	for _, skew := range []time.Duration{-time.Hour, time.Hour} {
		t.Run(skew.String(), func(t *testing.T) {
			publishedAt := localCreatedAt.Add(skew)
			for _, test := range []struct {
				name       string
				questionAt time.Time
				replyAt    time.Time
				settled    bool
			}{
				{"fresh", publishedAt, publishedAt.Add(time.Second), true},
				{"same millisecond", publishedAt, publishedAt, true},
				{"delayed old reply", publishedAt, publishedAt.Add(-time.Millisecond), false},
				{"missing publication time", time.Time{}, publishedAt.Add(time.Second), false},
				{"missing reply time", publishedAt, time.Time{}, false},
			} {
				t.Run(test.name, func(t *testing.T) {
					store := &fakeStore{replyMatch: baldastate.QuestionRecord{
						QuestionID: "question-1", Status: questioncmd.StatusPending,
						Provider: "fixture", ConversationKey: "conversation", ProviderMessageID: "root",
						CreatedAt: localCreatedAt, ProviderCreatedAt: test.questionAt,
						RequestJSON:     mustJSON(questioncmd.Request{Options: []questioncmd.Option{{ID: "allow", Label: "Allow once"}}}),
						InteractionJSON: mustJSON(questioncmd.InteractionContext{SessionID: "session"}),
						ResumeJSON:      mustJSON(questioncmd.ResumeTarget{To: "permission:review"}),
					}}
					result, err := New(store, nil, zerolog.Nop()).ResolveReplyDetailed(t.Context(), questioncmd.InboundReply{
						Provider: "fixture", ConversationKey: "conversation", ReplyToMessageID: "root",
						MessageID: "reply", Text: "1", SharedReplyRef: true,
						ReceivedAt: localCreatedAt.Add(time.Second), ProviderCreatedAt: test.replyAt,
					})
					if err != nil || !result.Matched || result.Settled != test.settled || result.Invalid == test.settled {
						t.Fatalf("reply=%+v error=%v, want settled=%v", result, err, test.settled)
					}
				})
			}
		})
	}
}
