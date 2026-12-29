package turncmd

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/locatorref"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/google/uuid"
)

const (
	SourceTelegram   = "telegram"
	SourceSlackAgent = "slackagent"
	SourceZulip      = "zulip"
	SourceMattermost = "mattermost"
	SourceWebhook    = "webhook"
	SourceSchedule   = "schedule"
	SourceAuto       = "auto"

	// ScheduleNoResult is the exact terminal response for a successful schedule with nothing to report.
	ScheduleNoResult = "NO_RESULT"
)

// ErrScheduledReportQueued marks a failed run whose bounded final report is already queued.
var ErrScheduledReportQueued = errors.New("scheduled report queued")

// ErrWebhookReportQueued marks a failed private webhook run with a final report queued.
var ErrWebhookReportQueued = errors.New("webhook report queued")

type SessionTurnPayload struct {
	// ArchiveID freezes the runtime lifetime at human admission.
	ArchiveID           string                            `json:"archive_id,omitempty"`
	Activation          *sessioncmd.Activation            `json:"activation,omitempty"`
	JobID               string                            `json:"job_id,omitempty"`
	Text                string                            `json:"text"`
	Attachments         []attachment.Descriptor           `json:"attachments,omitempty"`
	Locator             deliverycmd.Locator               `json:"locator"`
	ReportTo            *deliverycmd.Locator              `json:"report_to,omitempty"`
	ParentJobID         string                            `json:"parent_job_id,omitempty"`
	UserID              string                            `json:"user_id,omitempty"`           // Creation seed; selected session owns runtime identity.
	RequesterUserID     string                            `json:"requester_user_id,omitempty"` // Actual caller for attribution and approvals.
	AgentSessionID      string                            `json:"agent_session_id,omitempty"`  // Producer context; selected session owns provider lookup.
	ScheduledJobID      string                            `json:"scheduled_job_id,omitempty"`
	ScheduleOneShot     *bool                             `json:"schedule_one_shot,omitempty"`
	ScheduleKeepSession bool                              `json:"schedule_keep_session,omitempty"`
	ProviderID          string                            `json:"provider_id,omitempty"`
	SessionGeneration   int64                             `json:"session_generation,omitempty"`
	MessageID           int                               `json:"message_id,omitempty"`
	ReplyToMessageID    int                               `json:"reply_to_message_id,omitempty"`
	ReceivedAt          string                            `json:"received_at,omitempty"`
	SteeringMessages    []SteeringMessage                 `json:"steering_messages,omitempty"`
	TopicID             int                               `json:"topic_id,omitempty"`
	DeliveryFormat      deliveryfmt.DeliveryFormat        `json:"delivery_format,omitempty"`
	ProgressPolicy      deliveryfmt.ProgressPolicy        `json:"progress_policy,omitempty"`
	Deliver             bool                              `json:"deliver"`
	Source              string                            `json:"source,omitempty"`
	DedupeKey           string                            `json:"dedupe_key,omitempty"`
	QuestionID          string                            `json:"question_id,omitempty"`
	Metadata            *SessionTurnMetadata              `json:"metadata,omitempty,omitzero"`
	Skill               *runtimecatalogcmd.SkillSelection `json:"skill,omitempty"`
}

// SessionTurnMetadata carries application-owned cursors through durable turn delivery.
type SessionTurnMetadata struct {
	LatestMemoryAt string `json:"latest_memory_at,omitempty"`
}

// IsZero reports whether metadata carries no application cursor.
func (m *SessionTurnMetadata) IsZero() bool {
	return m == nil || strings.TrimSpace(m.LatestMemoryAt) == ""
}

// InboundID is the stable provider identity of one logical inbound message.
type InboundID string

// InboundOutcome describes how a provider adapter should settle intake.
type InboundOutcome string

const (
	InboundAccepted InboundOutcome = "accepted"
	InboundRetry    InboundOutcome = "retry"
	InboundTerminal InboundOutcome = "terminal"
)

// InboundSettlement is the provider-neutral result of processing inbound work.
type InboundSettlement struct {
	Outcome InboundOutcome `json:"outcome"`
	Reason  string         `json:"reason,omitempty"`
}

// NormalizedInbound represents one logical message after provider grouping.
type NormalizedInbound struct {
	// OriginalInput is captured before transport and runtime prompt enrichment.
	OriginalInput     *chatarchivecmd.Input      `json:"original_input,omitempty"`
	ID                InboundID                  `json:"id"`
	Text              string                     `json:"text"`
	Attachments       []attachment.Descriptor    `json:"attachments,omitempty"`
	Locator           deliverycmd.Locator        `json:"locator"`
	ProviderMessageID string                     `json:"provider_message_id,omitempty"`
	UserID            string                     `json:"user_id,omitempty"`
	MessageID         int                        `json:"message_id,omitempty"`
	ReplyToMessageID  int                        `json:"reply_to_message_id,omitempty"`
	TopicID           int                        `json:"topic_id,omitempty"`
	ReceivedAt        string                     `json:"received_at,omitempty"`
	DeliveryFormat    deliveryfmt.DeliveryFormat `json:"delivery_format"`
	ProgressPolicy    deliveryfmt.ProgressPolicy `json:"progress_policy,omitempty"`
	Direct            bool                       `json:"direct,omitempty"`
	Source            string                     `json:"source"`
}

// SessionTurn converts a normalized logical message into the durable turn wire.
func (m NormalizedInbound) SessionTurn() (SessionTurnPayload, error) {
	id := strings.TrimSpace(string(m.ID))
	if id == "" {
		return SessionTurnPayload{}, fmt.Errorf("inbound id is required")
	}
	if strings.TrimSpace(m.Locator.SessionID) == "" {
		return SessionTurnPayload{}, fmt.Errorf("session id is required")
	}
	if strings.TrimSpace(m.Locator.ChannelType) == "" {
		return SessionTurnPayload{}, fmt.Errorf("channel type is required")
	}
	if strings.TrimSpace(m.Source) == "" {
		return SessionTurnPayload{}, fmt.Errorf("inbound source is required")
	}
	return SessionTurnPayload{
		Text:             m.Text,
		Attachments:      attachment.NormalizeList(m.Attachments),
		Locator:          m.Locator,
		UserID:           strings.TrimSpace(m.UserID),
		MessageID:        m.MessageID,
		ReplyToMessageID: m.ReplyToMessageID,
		ReceivedAt:       strings.TrimSpace(m.ReceivedAt),
		TopicID:          m.TopicID,
		DeliveryFormat:   deliveryfmt.NormalizeDeliveryFormat(m.DeliveryFormat),
		ProgressPolicy:   m.ProgressPolicy,
		Deliver:          true,
		Source:           strings.TrimSpace(m.Source),
		DedupeKey:        m.Locator.ScopedKey(id),
	}, nil
}

type SteeringMessage struct {
	Attachments      []attachment.Descriptor `json:"attachments,omitempty"`
	ArchiveID        string                  `json:"archive_id,omitempty"`
	DedupeKey        string                  `json:"dedupe_key,omitempty"`
	MessageID        int                     `json:"message_id,omitempty"`
	ReplyToMessageID int                     `json:"reply_to_message_id,omitempty"`
	UserID           string                  `json:"user_id,omitempty"`
	ReceivedAt       string                  `json:"received_at,omitempty"`
	Text             string                  `json:"text,omitempty"`
}

type jobEnvelopePayload struct {
	Kind         string               `json:"kind"`
	ScheduledJob *ScheduledJobPayload `json:"scheduled_job,omitempty"`
	SessionTurn  *SessionTurnPayload  `json:"session_turn,omitempty"`
}

// ScheduledJobPayload is the frozen execution definition routed through a job actor.
type ScheduledJobPayload struct {
	ProviderID        string               `json:"provider_id,omitempty"`
	SessionGeneration int64                `json:"session_generation,omitempty"`
	JobID             string               `json:"job_id"`
	Content           string               `json:"content"`
	Locator           deliverycmd.Locator  `json:"locator"`
	ReportTo          *deliverycmd.Locator `json:"report_to,omitempty"`
	ParentJobID       string               `json:"parent_job_id,omitempty"`
	UserID            string               `json:"user_id"`
	TopicID           int                  `json:"topic_id,omitempty"`
	OneShot           *bool                `json:"one_shot,omitempty"`
	KeepSession       bool                 `json:"keep_session,omitempty"`
}

const (
	jobPayloadKindScheduledJob       = "scheduled_job"
	jobPayloadKindWebhookSessionTurn = "session_turn"
)

func SessionTurnEnvelope(payload SessionTurnPayload) (actorlayer.Envelope, error) {
	sessionID := strings.TrimSpace(payload.Locator.SessionID)
	if sessionID == "" {
		return actorlayer.Envelope{}, fmt.Errorf("session id is required")
	}
	if payload.Activation != nil {
		activation := payload.Activation.Clone()
		if err := activation.Validate(); err != nil {
			return actorlayer.Envelope{}, fmt.Errorf("invalid session activation: %w", err)
		}
		if activation.IntegrationID != payload.Locator.IntegrationID || activation.SessionID != sessionID {
			return actorlayer.Envelope{}, fmt.Errorf("session activation does not match locator")
		}
		payload.Activation = activation
	}
	id := uuid.NewString()
	dedupeKey := strings.TrimSpace(payload.DedupeKey)
	if dedupeKey == "" {
		dedupeKey = id
		payload.DedupeKey = dedupeKey
	}
	data, err := actorlayer.MarshalPayload(payload)
	if err != nil {
		return actorlayer.Envelope{}, fmt.Errorf("encode session turn payload: %w", err)
	}
	source := strings.TrimSpace(payload.Source)
	if source == "" {
		source = SourceTelegram
	}
	priority := 90
	namespace := baldaexecution.NamespaceHumanInbound
	kind := baldaexecution.KindMessage
	switch {
	case strings.EqualFold(source, SourceWebhook):
		priority = 80
		namespace = baldaexecution.NamespaceWebhookInbound
		kind = baldaexecution.KindWebhookEvent
	case strings.EqualFold(source, SourceSchedule):
		priority = 50
		namespace = baldaexecution.NamespaceScheduleInbound
	case strings.EqualFold(source, "agent"):
		namespace = baldaexecution.NamespaceGoalkeeperCommand
	}
	return actorlayer.Envelope{
		ID:        id,
		Namespace: namespace,
		Kind:      kind,
		From:      actorlayer.ActorAddress{Target: source, Key: firstNonEmpty(payload.UserID, payload.Locator.AddressKey, "unknown")},
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeSession, Key: payload.Locator.SessionID},
		Meta:      baldaexecution.WithSessionIDMeta(baldaexecution.WithJobIDMeta(nil, payload.JobID), payload.Locator.SessionID),
		Priority:  priority,
		DedupeKey: dedupeKey,
		Payload:   data,
	}, nil
}

func WebhookJobEnvelope(payload SessionTurnPayload, routeName string, requestID string) (actorlayer.Envelope, string, error) {
	dedupeBase := strings.TrimSpace(payload.DedupeKey)
	if dedupeBase == "" {
		dedupeBase = strings.Join([]string{"webhook", strings.TrimSpace(routeName), strings.TrimSpace(requestID)}, ":")
	}
	trimmedRoute := strings.ToLower(strings.TrimSpace(routeName))
	var routePart strings.Builder
	lastDash := false
	for _, r := range trimmedRoute {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			routePart.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_':
			routePart.WriteRune(r)
			lastDash = false
		default:
			if routePart.Len() > 0 && !lastDash {
				routePart.WriteByte('-')
				lastDash = true
			}
		}
		if routePart.Len() >= 48 {
			break
		}
	}
	part := strings.Trim(routePart.String(), "-_")
	if part == "" {
		part = "inbound"
	}
	jobID := "webhook-" + part + "-" + shortJobHash(dedupeBase)
	payload.JobID = jobID
	payload.DedupeKey = dedupeBase + ":session"
	data, err := actorlayer.MarshalPayload(jobEnvelopePayload{
		Kind:        jobPayloadKindWebhookSessionTurn,
		SessionTurn: &payload,
	})
	if err != nil {
		return actorlayer.Envelope{}, "", fmt.Errorf("encode webhook job payload: %w", err)
	}
	return actorlayer.Envelope{
		ID:        jobID + ":job",
		Namespace: baldaexecution.NamespaceWebhookInbound,
		Kind:      baldaexecution.KindWebhookEvent,
		From:      actorlayer.ActorAddress{Target: "webhook", Key: firstNonEmpty(routeName, requestID, "inbound")},
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeJob, Key: jobID},
		Meta:      baldaexecution.WithSessionIDMeta(baldaexecution.WithJobIDMeta(nil, jobID), payload.Locator.SessionID),
		Priority:  80,
		DedupeKey: dedupeBase + ":job",
		Payload:   data,
	}, jobID, nil
}

func ScheduledJobEnvelope(
	scheduledJobID string,
	content string,
	locator deliverycmd.Locator,
	reportTo *deliverycmd.Locator,
	userID string,
	topicID int,
	dispatchKey string,
) (actorlayer.Envelope, error) {
	return ScheduledJobPayload{JobID: scheduledJobID, Content: content, Locator: locator, ReportTo: reportTo,
		UserID: userID, TopicID: topicID}.Envelope(dispatchKey)
}

// InternalOneShotEnvelope preserves the existing ordinary-session timer behavior.
func InternalOneShotEnvelope(scheduledJobID, content string, locator deliverycmd.Locator,
	reportTo *deliverycmd.Locator, userID string, topicID int, dispatchKey string) (actorlayer.Envelope, error) {
	oneShot := true
	return ScheduledJobPayload{JobID: scheduledJobID, Content: content, Locator: locator, ReportTo: reportTo,
		UserID: userID, TopicID: topicID, OneShot: &oneShot}.Envelope(dispatchKey)
}

// Envelope binds this job and its private execution context to the same durable command.
func (p ScheduledJobPayload) Envelope(dispatchKey string) (actorlayer.Envelope, error) {
	p.JobID = strings.TrimSpace(p.JobID)
	p.UserID = strings.TrimSpace(p.UserID)
	if p.OneShot == nil {
		p.OneShot = new(bool)
	}
	data, err := actorlayer.MarshalPayload(jobEnvelopePayload{Kind: jobPayloadKindScheduledJob, ScheduledJob: &p})
	if err != nil {
		return actorlayer.Envelope{}, fmt.Errorf("encode scheduled job payload: %w", err)
	}
	jobID := "scheduled-" + p.JobID + "-" + strings.TrimSpace(dispatchKey)
	executionSessionID := ScheduledRunSessionID(jobID, p.JobID, p.KeepSession, p.SessionGeneration)
	if *p.OneShot {
		executionSessionID = p.Locator.SessionID
	}
	return actorlayer.Envelope{
		ID:        uuid.NewString(),
		Namespace: baldaexecution.NamespaceScheduleInbound,
		Kind:      baldaexecution.KindScheduledJob,
		From:      actorlayer.ActorAddress{Target: "schedule", Key: p.JobID},
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeJob, Key: jobID},
		Meta:      baldaexecution.WithSessionIDMeta(baldaexecution.WithJobIDMeta(nil, jobID), executionSessionID),
		DedupeKey: strings.TrimSpace(dispatchKey),
		Payload:   data,
	}, nil
}

// ScheduledExecutionSessionID isolates a run from the recipient's chat and is stable on replay.
func ScheduledExecutionSessionID(jobID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(jobID)))
	return fmt.Sprintf("sch-%x", sum[:16])
}

// ScheduledRunSessionID derives the session used at publication, execution and settlement.
func ScheduledRunSessionID(jobID, scheduleID string, keepSession bool, generation int64) string {
	if keepSession {
		return RetainedScheduledExecutionSessionID(scheduleID, generation)
	}
	return ScheduledExecutionSessionID(jobID)
}

// RetainedScheduledExecutionSessionID keeps the original identity for generation zero.
func RetainedScheduledExecutionSessionID(scheduleID string, generation int64) string {
	if generation == 0 {
		return PersistentScheduledExecutionSessionID(scheduleID)
	}
	return ScheduledExecutionSessionID(fmt.Sprintf("schedule-generation:%d:%s", generation, strings.TrimSpace(scheduleID)))
}

// PersistentScheduledExecutionSessionID identifies the schedule FIFO and its initial private context.
func PersistentScheduledExecutionSessionID(scheduledJobID string) string {
	return ScheduledExecutionSessionID("schedule:" + strings.TrimSpace(scheduledJobID))
}

// ScheduledExecutionUserID returns the private runtime user bound to a schedule session.
func ScheduledExecutionUserID(sessionID string) string {
	return "schedule-" + strings.TrimSpace(sessionID)
}

// IsPrivateRun identifies an isolated schedule or webhook execution session.
func IsPrivateRun(source, sessionID string) bool {
	prefix := ""
	switch source {
	case SourceSchedule:
		prefix = "sch-"
	case SourceWebhook:
		prefix = "wh-"
	default:
		return false
	}
	if len(sessionID) != len(prefix)+32 || !strings.HasPrefix(sessionID, prefix) {
		return false
	}
	for _, digit := range sessionID[len(prefix):] {
		if digit < '0' || digit > '9' {
			if digit < 'a' || digit > 'f' {
				return false
			}
		}
	}
	return true
}

// PrivateScheduledTurn isolates a recurring run from every delivery address.
func PrivateScheduledTurn(payload SessionTurnPayload) (SessionTurnPayload, error) {
	if strings.TrimSpace(payload.JobID) == "" || strings.TrimSpace(payload.ScheduledJobID) == "" {
		return SessionTurnPayload{}, fmt.Errorf("scheduled turn requires job and schedule ids")
	}
	var report *deliverycmd.Locator
	if payload.ReportTo != nil {
		canonical, err := locatorref.Parse(locatorref.Format(*payload.ReportTo))
		if err != nil {
			return SessionTurnPayload{}, fmt.Errorf("scheduled report locator: %w", err)
		}
		if payload.ReportTo.IntegrationID != "" {
			if strings.TrimSpace(payload.ReportTo.SessionID) == "" {
				return SessionTurnPayload{}, fmt.Errorf("scheduled report session is required")
			}
			canonical.IntegrationID = payload.ReportTo.IntegrationID
			canonical.SessionID = payload.ReportTo.SessionID
		}
		report = &canonical
	}
	sessionID := ScheduledRunSessionID(payload.JobID, payload.ScheduledJobID, payload.ScheduleKeepSession, payload.SessionGeneration)
	private, err := deliverycmd.NewLocator(SourceSchedule, sessionID,
		fmt.Sprintf(`{"run_id":%q}`, sessionID), sessionID)
	if err != nil {
		return SessionTurnPayload{}, err
	}
	payload.Locator = private
	payload.ReportTo = report
	payload.Deliver = report != nil
	if strings.TrimSpace(payload.UserID) == "" {
		payload.UserID = ScheduledExecutionUserID(private.SessionID)
	}
	return payload, nil
}

func NormalizeSessionDeliveryOptions(payload SessionTurnPayload) deliveryfmt.Options {
	return deliveryfmt.NormalizeOptions(deliveryfmt.Options{
		DeliveryFormat: payload.DeliveryFormat,
		ProgressPolicy: payload.ProgressPolicy,
	})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// RenderSteeringBatchText preserves the provider prompt shape after replay filtering.
func RenderSteeringBatchText(messages []SteeringMessage) string {
	if len(messages) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Steering messages:\n")
	for i, msg := range messages {
		if i > 0 {
			b.WriteByte('\n')
		}
		ts := strings.TrimSpace(msg.ReceivedAt)
		if ts == "" {
			ts = "unknown_time"
		}
		b.WriteString("- [")
		b.WriteString(ts)
		b.WriteString("] ")
		b.WriteString(strings.TrimSpace(msg.Text))
	}
	return b.String()
}
