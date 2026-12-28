//go:build unit || (!integration && !e2e)

package turncmd

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	"github.com/baldaworks/go-actorlayer"
)

func TestSessionTurnEnvelopeCarriesGeneratedDedupeKeyInPayload(t *testing.T) {
	t.Parallel()

	env, err := SessionTurnEnvelope(SessionTurnPayload{
		Text: "test",
		Locator: deliverycmd.Locator{
			SessionID: "tg-1-0",
		},
	})
	if err != nil {
		t.Fatalf("SessionTurnEnvelope() error = %v", err)
	}
	if env.DedupeKey == "" {
		t.Fatal("envelope dedupe key is empty")
	}
	if env.DedupeKey != env.ID {
		t.Fatalf("generated dedupe key = %q, want envelope ID %q", env.DedupeKey, env.ID)
	}

	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.DedupeKey != env.DedupeKey {
		t.Fatalf("payload dedupe key = %q, want %q", payload.DedupeKey, env.DedupeKey)
	}
}

func TestSessionTurnEnvelopeCarriesImmutableActivation(t *testing.T) {
	t.Parallel()

	activation := &sessioncmd.Activation{
		Kind: sessioncmd.ActivationCreated, SessionID: "tg-1-0",
		Runtime:  sessioncmd.RuntimeSummary{PublicRuntimeMetadata: sessioncmd.PublicRuntimeMetadata{MCPServers: []string{"balda"}}},
		Warnings: []sessioncmd.WarningCode{sessioncmd.WarningWorkspaceSyncSkipped},
	}
	env, err := SessionTurnEnvelope(SessionTurnPayload{
		Locator: deliverycmd.Locator{SessionID: "tg-1-0"}, Activation: activation,
	})
	if err != nil {
		t.Fatalf("SessionTurnEnvelope() error = %v", err)
	}
	activation.Runtime.MCPServers[0] = "mutated"
	activation.Warnings[0] = sessioncmd.WarningCode("mutated")
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Activation == nil || payload.Activation.SessionID != "tg-1-0" || payload.Activation.Runtime.MCPServers[0] != "balda" || payload.Activation.Warnings[0] != sessioncmd.WarningWorkspaceSyncSkipped {
		t.Fatalf("durable activation = %+v", payload.Activation)
	}
}

func TestSessionTurnActivationValidationAndBackwardCompatibility(t *testing.T) {
	t.Parallel()

	legacy, err := json.Marshal(SessionTurnPayload{Locator: deliverycmd.Locator{SessionID: "tg-1-0"}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(legacy, []byte(`"activation"`)) {
		t.Fatalf("nil activation must be omitted: %s", legacy)
	}
	var decoded SessionTurnPayload
	if err := json.Unmarshal([]byte(`{"text":"legacy","locator":{"session_id":"tg-1-0"}}`), &decoded); err != nil || decoded.Activation != nil {
		t.Fatalf("legacy payload decode = %+v, %v", decoded, err)
	}

	valid := &sessioncmd.Activation{Kind: sessioncmd.ActivationCreated, SessionID: "other"}
	if _, err := SessionTurnEnvelope(SessionTurnPayload{Locator: deliverycmd.Locator{SessionID: "tg-1-0"}, Activation: valid}); err == nil {
		t.Fatal("expected activation/session mismatch rejection")
	}
	invalid := valid.Clone()
	invalid.SessionID = "tg-1-0"
	invalid.Kind = "unknown"
	if _, err := SessionTurnEnvelope(SessionTurnPayload{Locator: deliverycmd.Locator{SessionID: "tg-1-0"}, Activation: invalid}); err == nil {
		t.Fatal("expected invalid activation rejection")
	}
}

func TestSessionTurnMetadataIsOmittedWhenAbsent(t *testing.T) {
	t.Parallel()

	for _, payload := range []SessionTurnPayload{
		{},
		{Metadata: &SessionTurnMetadata{}},
	} {
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		if bytes.Contains(data, []byte(`"metadata"`)) {
			t.Fatalf("json.Marshal() = %s, want metadata omitted", data)
		}
	}
}

func TestSessionTurnEnvelopePreservesMemoryMetadata(t *testing.T) {
	t.Parallel()

	const latestMemoryAt = "2026-08-20T10:00:00.123456789Z"
	env, err := SessionTurnEnvelope(SessionTurnPayload{
		Locator:  deliverycmd.Locator{SessionID: "tg-1-0"},
		Metadata: &SessionTurnMetadata{LatestMemoryAt: latestMemoryAt},
	})
	if err != nil {
		t.Fatalf("SessionTurnEnvelope() error = %v", err)
	}

	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Metadata == nil || payload.Metadata.LatestMemoryAt != latestMemoryAt {
		t.Fatalf("metadata = %+v, want latest_memory_at %q", payload.Metadata, latestMemoryAt)
	}
}

func TestSessionTurnEnvelopePreservesPinnedSkillSelection(t *testing.T) {
	t.Parallel()

	selection := runtimecatalogcmd.SkillSelection{
		Snapshot: "snapshot-1",
		Ref: runtimecatalogcmd.SkillRef{
			Source:   runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindPlugin, Name: "demo"},
			Revision: "revision-1",
			Name:     "review",
		},
	}
	env, err := SessionTurnEnvelope(SessionTurnPayload{
		Locator: deliverycmd.Locator{SessionID: "tg-1-0"},
		Skill:   &selection,
	})
	if err != nil {
		t.Fatalf("SessionTurnEnvelope() error = %v", err)
	}
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Skill == nil || *payload.Skill != selection {
		t.Fatalf("skill selection = %+v, want %+v", payload.Skill, selection)
	}
}

func TestWebhookJobEnvelopePreservesNestedMemoryMetadata(t *testing.T) {
	t.Parallel()

	const latestMemoryAt = "2026-08-20T10:00:00Z"
	env, _, err := WebhookJobEnvelope(SessionTurnPayload{
		Locator:  deliverycmd.Locator{SessionID: "webhook-1"},
		Metadata: &SessionTurnMetadata{LatestMemoryAt: latestMemoryAt},
	}, "test", "request-1")
	if err != nil {
		t.Fatalf("WebhookJobEnvelope() error = %v", err)
	}

	var payload jobEnvelopePayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatalf("decode job payload: %v", err)
	}
	if payload.SessionTurn == nil || payload.SessionTurn.Metadata == nil ||
		payload.SessionTurn.Metadata.LatestMemoryAt != latestMemoryAt {
		t.Fatalf("nested session metadata = %+v, want latest_memory_at %q", payload.SessionTurn, latestMemoryAt)
	}
}

func TestWebhookJobEnvelopeKeepsIdentityOnRetry(t *testing.T) {
	t.Parallel()
	payload := SessionTurnPayload{Text: "event", DedupeKey: "webhook:events:req-1",
		Locator: deliverycmd.Locator{ChannelType: "webhook", AddressKey: "wh-1", AddressJSON: `{}`, SessionID: "wh-1"}}
	first, firstJobID, err := WebhookJobEnvelope(payload, "events", "req-1")
	if err != nil {
		t.Fatal(err)
	}
	retry, retryJobID, err := WebhookJobEnvelope(payload, "events", "req-1")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || first.ID != retry.ID || firstJobID != retryJobID || first.DedupeKey != retry.DedupeKey {
		t.Fatalf("retry identity changed: first=%+v, retry=%+v", first, retry)
	}
	other := payload
	other.DedupeKey = "webhook:events:req-2"
	distinct, distinctJobID, err := WebhookJobEnvelope(other, "events", "req-2")
	if err != nil {
		t.Fatal(err)
	}
	if distinct.ID == first.ID || distinctJobID == firstJobID {
		t.Fatalf("distinct request reused identity: %+v / %+v", first, distinct)
	}
	other.DedupeKey = payload.DedupeKey + ":session"
	suffixed, suffixedJobID, err := WebhookJobEnvelope(other, "events", "req-1")
	if err != nil {
		t.Fatal(err)
	}
	if suffixed.ID == first.ID || suffixedJobID == firstJobID {
		t.Fatalf("distinct suffix-bearing key reused identity: %+v / %+v", first, suffixed)
	}
}

func TestSessionTurnEnvelopePreservesExplicitDedupeKey(t *testing.T) {
	t.Parallel()

	env, err := SessionTurnEnvelope(SessionTurnPayload{
		Text:      "test",
		DedupeKey: "transport-message-1",
		Locator: deliverycmd.Locator{
			SessionID: "tg-1-0",
		},
	})
	if err != nil {
		t.Fatalf("SessionTurnEnvelope() error = %v", err)
	}
	if env.DedupeKey != "transport-message-1" {
		t.Fatalf("dedupe key = %q, want transport-message-1", env.DedupeKey)
	}
}

func TestPrivateScheduledTurnDoesNotRequireAReportAddress(t *testing.T) {
	t.Parallel()

	const jobID = "scheduled-daily-slot"
	turn, err := PrivateScheduledTurn(SessionTurnPayload{JobID: jobID, ScheduledJobID: "daily"})
	if err != nil {
		t.Fatalf("PrivateScheduledTurn() error = %v", err)
	}
	if turn.Locator.SessionID != ScheduledExecutionSessionID(jobID) || turn.Locator.ChannelType != SourceSchedule {
		t.Fatalf("private execution locator = %+v", turn.Locator)
	}
	if turn.ReportTo != nil || turn.Deliver {
		t.Fatalf("delivery enabled without report locator: %+v", turn)
	}
	if turn.UserID == "" {
		t.Fatal("private execution user ID is empty")
	}
}

func TestPrivateScheduledTurnKeepsStableScheduleSession(t *testing.T) {
	t.Parallel()

	first, err := PrivateScheduledTurn(SessionTurnPayload{
		JobID: "scheduled-daily-first", ScheduledJobID: "daily", ScheduleKeepSession: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := PrivateScheduledTurn(SessionTurnPayload{
		JobID: "scheduled-daily-second", ScheduledJobID: "daily", ScheduleKeepSession: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := PersistentScheduledExecutionSessionID("daily")
	if first.Locator.SessionID != want || second.Locator.SessionID != want {
		t.Fatalf("retained session IDs = %q, %q, want %q", first.Locator.SessionID, second.Locator.SessionID, want)
	}
	if first.UserID != ScheduledExecutionUserID(want) || second.UserID != first.UserID {
		t.Fatalf("retained user IDs = %q, %q", first.UserID, second.UserID)
	}
	other, err := PrivateScheduledTurn(SessionTurnPayload{
		JobID: "scheduled-weekly-first", ScheduledJobID: "weekly", ScheduleKeepSession: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if other.Locator.SessionID == want {
		t.Fatalf("different schedules share retained session %q", want)
	}

	ordinaryFirst, err := PrivateScheduledTurn(SessionTurnPayload{
		JobID: "scheduled-daily-ordinary-first", ScheduledJobID: "daily",
	})
	if err != nil {
		t.Fatal(err)
	}
	ordinarySecond, err := PrivateScheduledTurn(SessionTurnPayload{
		JobID: "scheduled-daily-ordinary-second", ScheduledJobID: "daily",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ordinaryFirst.Locator.SessionID == ordinarySecond.Locator.SessionID {
		t.Fatalf("ordinary runs share private session %q", ordinaryFirst.Locator.SessionID)
	}
}

func TestNormalizedInboundCarriesOneOrderedAttachmentSetThroughDurableTurn(t *testing.T) {
	t.Parallel()

	const firstFileID = "first"
	firstBlob := &attachment.BlobRef{Store: "files", Key: "first-key"}
	inbound := NormalizedInbound{
		ID:   " telegram:9001:media-group-17 ",
		Text: "two files",
		Attachments: []attachment.Descriptor{
			{Kind: attachment.KindDocument, FileID: firstFileID, FileName: "a.txt", Blob: firstBlob},
			{Kind: attachment.KindDocument, FileID: "second", FileName: "b.txt"},
		},
		Locator: deliverycmd.Locator{
			SessionID:   "tg-9001-77",
			ChannelType: deliveryfmt.TransportTelegram,
			AddressKey:  "9001:77",
		},
		ProviderMessageID: "17",
		UserID:            "101",
		MessageID:         41,
		ReplyToMessageID:  40,
		TopicID:           77,
		ReceivedAt:        "2026-08-04T09:00:00Z",
		DeliveryFormat:    deliveryfmt.DeliveryFormatRichMarkdown,
		ProgressPolicy:    deliveryfmt.ProgressPolicy{Typing: true, PlanUpdates: true},
		Direct:            true,
		Source:            SourceTelegram,
	}

	payload, err := inbound.SessionTurn()
	if err != nil {
		t.Fatalf("SessionTurn() error = %v", err)
	}
	if payload.DedupeKey != "telegram:9001:media-group-17" {
		t.Fatalf("dedupe key = %q, want stable logical inbound ID", payload.DedupeKey)
	}
	if !payload.Deliver {
		t.Fatal("normalized inbound turn deliver = false, want user-facing delivery")
	}
	if payload.MessageID != 41 || payload.ReplyToMessageID != 40 || payload.TopicID != 77 {
		t.Fatalf("message metadata = %+v, want normalized values", payload)
	}
	if !payload.ProgressPolicy.Typing || !payload.ProgressPolicy.PlanUpdates {
		t.Fatalf("progress policy = %+v, want normalized values", payload.ProgressPolicy)
	}
	if len(payload.Attachments) != 2 || payload.Attachments[0].FileID != firstFileID || payload.Attachments[1].FileID != "second" {
		t.Fatalf("attachments = %+v, want original order", payload.Attachments)
	}

	inbound.Attachments[0].FileID = "changed-after-conversion"
	firstBlob.Key = "changed-after-conversion"
	if payload.Attachments[0].FileID != firstFileID {
		t.Fatalf("payload attachment changed through source alias: %+v", payload.Attachments[0])
	}
	if payload.Attachments[0].Blob == nil || payload.Attachments[0].Blob.Key != "first-key" {
		t.Fatalf("payload blob changed through source alias: %+v", payload.Attachments[0].Blob)
	}

	env, err := SessionTurnEnvelope(payload)
	if err != nil {
		t.Fatalf("SessionTurnEnvelope() error = %v", err)
	}
	var durable SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &durable); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if durable.DeliveryFormat != deliveryfmt.DeliveryFormatRichMarkdown {
		t.Fatalf("delivery format = %q, want %q", durable.DeliveryFormat, deliveryfmt.DeliveryFormatRichMarkdown)
	}
	if len(durable.Attachments) != 2 || durable.Attachments[0].FileID != firstFileID || durable.Attachments[1].FileID != "second" {
		t.Fatalf("durable attachments = %+v, want original order", durable.Attachments)
	}
}

func TestPrivateScheduledTurnPreservesReportIntegration(t *testing.T) {
	report := deliverycmd.Locator{IntegrationID: "report-bot", ChannelType: "telegram", AddressKey: "70:9", SessionID: "imported-id"}
	got, err := PrivateScheduledTurn(SessionTurnPayload{JobID: "job", ScheduledJobID: "daily", ReportTo: &report})
	if err != nil || got.ReportTo == nil || got.ReportTo.IntegrationID != report.IntegrationID || got.ReportTo.SessionID != report.SessionID || got.Locator.IntegrationID != "" {
		t.Fatalf("private execution and report destination: %+v, err=%v", got, err)
	}
}
