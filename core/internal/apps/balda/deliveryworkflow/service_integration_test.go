//go:build integration

package deliveryworkflow

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
)

func TestHandlePersistsPermanentPreparationFailureForFinalReport(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	const jobID = "webhook-report-preparation-failure"
	if _, err := provider.Jobs().CreateJob(t.Context(), baldastate.JobRecord{
		ID: jobID, Objective: "request", Status: baldastate.JobStatusCompleted,
	}); err != nil {
		t.Fatal(err)
	}
	registry := workflowTestRegistry(t, workflowTestFormatter{
		name: deliveryfmt.NameTelegramRichMarkdown, err: errors.New("formatter rejected output"),
	}, true)
	dispatcher := &recordingFormattedDispatcher{}
	service := NewWithRegistry(dispatcher, registry, provider.Jobs(), nil, nil, nil, zerolog.Nop())
	payload := deliverycmd.Payload{
		Locator: deliverycmd.Locator{ChannelType: deliveryfmt.TransportTelegram, AddressKey: "1:0", SessionID: "tg-1-0"},
		Mode:    deliverycmd.ModeAgentReply, Settlement: deliverycmd.SettlementOutbox,
		DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown, JobID: jobID, Text: "report",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	env := actorlayer.Envelope{
		ID: "report-delivery", DedupeKey: jobID + ":delivery:final", Kind: "delivery.command",
		Meta:    map[string]string{"job_id": jobID},
		Payload: actorlayer.Payload{Encoding: actorlayer.EncodingJSON, Data: raw},
	}
	if err := service.Handle(t.Context(), env, payload); actorlayer.ClassifyError(err) != actorlayer.ErrorKindPermanent {
		t.Fatalf("delivery error = %v, want permanent", err)
	}
	if len(dispatcher.deliveries) != 0 {
		t.Fatalf("provider sends = %d, want none", len(dispatcher.deliveries))
	}
	receipt, found, err := provider.Jobs().FinalDelivery(t.Context(), jobID)
	if err != nil || !found || receipt.Status != baldastate.DeliveryStatusFailed || receipt.Error != permanentDeliveryFailure {
		t.Fatalf("final receipt = %+v, found=%t err=%v", receipt, found, err)
	}
	successRegistry := workflowTestRegistry(t, workflowTestFormatter{
		name: deliveryfmt.NameTelegramRichMarkdown,
	}, true)
	retryDispatcher := &recordingFormattedDispatcher{}
	retryService := NewWithRegistry(retryDispatcher, successRegistry, provider.Jobs(), nil, nil, nil, zerolog.Nop())
	if err := retryService.Handle(t.Context(), env, payload); err != nil {
		t.Fatalf("duplicate terminal delivery = %v, want no-op", err)
	}
	if len(retryDispatcher.deliveries) != 0 {
		t.Fatalf("duplicate provider sends = %d, want none", len(retryDispatcher.deliveries))
	}
}

func TestHandleAmbiguousDeliveryRetainsSendingAndPreventsResendAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dbPath := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "delivery.db"))
	store1, err := baldastate.NewSQLiteProvider(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}

	ambiguousErr := deliverycmd.AmbiguousError(errors.New("telegram timeout"))
	delivery1 := &failingDeliveryDispatcher{err: ambiguousErr}
	service1 := New(delivery1, store1.Jobs(), nil, nil, nil, zerolog.Nop())

	payload := deliverycmd.Payload{
		Locator: deliverycmd.Locator{
			ChannelType: "telegram",
			AddressKey:  "-1001:0",
			AddressJSON: `{"chat_id":-1001,"topic_id":0}`,
			SessionID:   "tg--1001-0",
		},
		Mode:       deliverycmd.ModeAgentReply,
		Settlement: deliverycmd.SettlementOutbox,
		Text:       "hello",
	}

	payloadData, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	env := actorlayer.Envelope{
		ID:   "delivery-1",
		Kind: "delivery.command",
		Payload: actorlayer.Payload{
			Encoding: actorlayer.EncodingJSON,
			Data:     payloadData,
		},
	}

	err1 := service1.Handle(ctx, env, payload)
	if err1 == nil {
		t.Fatal("Handle() error = nil, want external delivery error")
	}
	if actorlayer.ClassifyError(err1) != actorlayer.ErrorKindExternalDelivery {
		t.Fatalf("Handle() error kind = %v (err: %v), want %v", actorlayer.ClassifyError(err1), err1, actorlayer.ErrorKindExternalDelivery)
	}
	if delivery1.calls != 1 {
		t.Fatalf("delivery1.calls = %d, want 1", delivery1.calls)
	}

	if err := store1.Close(); err != nil {
		t.Fatalf("store1.Close() error = %v", err)
	}

	store2, err := baldastate.NewSQLiteProvider(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = store2.Close() })

	delivery2 := &failingDeliveryDispatcher{}
	service2 := New(delivery2, store2.Jobs(), nil, nil, nil, zerolog.Nop())

	err2 := service2.Handle(ctx, env, payload)
	if err2 == nil {
		t.Fatal("Handle() error = nil, want transient error preventing resend")
	}
	if actorlayer.ClassifyError(err2) != actorlayer.ErrorKindTransient {
		t.Fatalf("Handle() error kind = %v, want %v", actorlayer.ClassifyError(err2), actorlayer.ErrorKindTransient)
	}
	if !strings.Contains(err2.Error(), "ambiguous sending status; automatic resend is disabled") {
		t.Fatalf("Handle() error message = %q, want ambiguous sending status error", err2.Error())
	}
	if delivery2.calls != 0 {
		t.Fatalf("delivery2.calls = %d, want 0 (no resend allowed)", delivery2.calls)
	}
}

type publishedQuestionDispatcher struct {
	result deliverycmd.Result
	calls  int
}

func (d *publishedQuestionDispatcher) Dispatch(context.Context, Delivery) (deliverycmd.Result, error) {
	d.calls++
	return d.result, nil
}

func TestQuestionPublicationTimeSurvivesOutboxRestart(t *testing.T) {
	ctx := t.Context()
	path := statetest.TempSQLite(t)
	provider, err := baldastate.NewSQLiteProvider(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	publishedAt := time.Date(2026, 1, 1, 1, 2, 3, 456000000, time.UTC)
	dispatcher := &publishedQuestionDispatcher{result: deliverycmd.Result{ProviderMessageID: "root", ProviderCreatedAt: publishedAt}}
	binder := &testQuestionBinder{}
	payload := deliverycmd.Payload{
		Locator: deliverycmd.Locator{ChannelType: "mattermost", AddressKey: "conversation", AddressJSON: `{}`, SessionID: "session"},
		Mode:    deliverycmd.ModeAgentReply, Settlement: deliverycmd.SettlementOutbox,
		Refs: map[string]string{"question_id": "question-1"}, Text: "Allow operation?",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	envelope := actorlayer.Envelope{ID: "question-delivery", Kind: "delivery.agent_reply", Payload: actorlayer.Payload{Encoding: actorlayer.EncodingJSON, Data: raw}}
	service := New(dispatcher, provider.Jobs(), nil, binder, nil, zerolog.Nop())
	if err := service.Handle(ctx, envelope, payload); err != nil {
		t.Fatal(err)
	}
	if !binder.ref.ProviderCreatedAt.Equal(publishedAt) {
		t.Fatalf("first binding=%+v", binder.ref)
	}
	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := baldastate.NewSQLiteProvider(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	recovered := &testQuestionBinder{}
	service = New(dispatcher, reopened.Jobs(), nil, recovered, nil, zerolog.Nop())
	if err := service.Handle(ctx, envelope, payload); err != nil {
		t.Fatal(err)
	}
	if dispatcher.calls != 1 || !recovered.ref.ProviderCreatedAt.Equal(publishedAt) || recovered.ref.ProviderMessageID != "root" {
		t.Fatalf("recovered binding=%+v dispatches=%d", recovered.ref, dispatcher.calls)
	}
}
