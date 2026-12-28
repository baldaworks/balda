package goalkeepercmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/go-actorlayer"
	"github.com/google/uuid"
)

const (
	PayloadKindGoal      = "goal"
	PayloadKindQuestion  = "question"
	DefaultMaxIterations = 25
	resumeMetaKey        = "goal_resume"
	resumeMetaValue      = "true"
)

type EnvelopePayload struct {
	Kind     string           `json:"kind"`
	Goal     *JobPayload      `json:"goal,omitempty"`
	Question *QuestionPayload `json:"question,omitempty"`
}

type JobPayload struct {
	JobID           string              `json:"job_id,omitempty"`
	Locator         deliverycmd.Locator `json:"locator"`
	DeliveryOptions deliveryfmt.Options `json:"delivery_options,omitempty,omitzero"`
	Objective       string              `json:"objective"`
	TransportUserID string              `json:"transport_user_id"`
	MaxIterations   int                 `json:"max_iterations,omitempty"`
}

type QuestionPayload struct {
	JobID      string `json:"job_id,omitempty"`
	QuestionID string `json:"question_id"`
	Action     string `json:"action"`
	AnswerText string `json:"answer_text,omitempty"`
	AnsweredAt string `json:"answered_at,omitempty"`
	TimedOutAt string `json:"timed_out_at,omitempty"`
}

func JobEnvelope(
	from actorlayer.ActorAddress,
	locator deliverycmd.Locator,
	objective string,
	transportUserID string,
	maxIterations int,
) (actorlayer.Envelope, error) {
	return JobEnvelopeWithOptions(from, locator, deliveryfmt.Options{}, objective, transportUserID, maxIterations)
}

func JobEnvelopeWithOptions(
	from actorlayer.ActorAddress,
	locator deliverycmd.Locator,
	deliveryOptions deliveryfmt.Options,
	objective string,
	transportUserID string,
	maxIterations int,
) (actorlayer.Envelope, error) {
	from.Target = strings.TrimSpace(from.Target)
	from.Key = strings.TrimSpace(from.Key)
	if from.Target == "" {
		return actorlayer.Envelope{}, errors.New("goalkeeper provenance target is required")
	}
	if from.Key == "" {
		from.Key = strings.TrimSpace(firstNonEmpty(transportUserID, locator.AddressKey))
	}
	if from.Key == "" {
		return actorlayer.Envelope{}, errors.New("goalkeeper provenance key is required")
	}
	locChannelType := strings.TrimSpace(locator.ChannelType)
	if locChannelType != "" && !strings.EqualFold(from.Target, locChannelType) {
		return actorlayer.Envelope{}, fmt.Errorf("goalkeeper provenance target %q does not match locator channel_type %q", from.Target, locChannelType)
	}
	sessionID := strings.TrimSpace(locator.SessionID)
	if sessionID == "" {
		return actorlayer.Envelope{}, errors.New("locator session_id is required")
	}

	jobID := "goal-" + sessionID + "-" + uuid.NewString()
	payload := EnvelopePayload{
		Kind: PayloadKindGoal,
		Goal: &JobPayload{
			JobID:           jobID,
			Locator:         locator,
			DeliveryOptions: deliveryfmt.NormalizeOptions(deliveryOptions),
			Objective:       strings.TrimSpace(objective),
			TransportUserID: strings.TrimSpace(transportUserID),
			MaxIterations:   NormalizeMaxIterations(maxIterations),
		},
	}
	data, err := actorlayer.MarshalPayload(payload)
	if err != nil {
		return actorlayer.Envelope{}, fmt.Errorf("encode goalkeeper job payload: %w", err)
	}
	env := actorlayer.Envelope{
		ID:        uuid.NewString(),
		Namespace: baldaexecution.NamespaceGoalkeeperCommand,
		Kind:      baldaexecution.KindGoal,
		From:      from,
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeGoalkeeper, Key: jobID},
		Meta:      baldaexecution.WithSessionIDMeta(baldaexecution.WithJobIDMeta(nil, jobID), sessionID),
		Priority:  90,
		Payload:   data,
	}
	if err := env.Validate(); err != nil {
		return actorlayer.Envelope{}, fmt.Errorf("validate goalkeeper job envelope: %w", err)
	}
	return env, nil
}

func ResumeEnvelope(payload JobPayload) (actorlayer.Envelope, error) {
	trimmedJobID := strings.TrimSpace(payload.JobID)
	if trimmedJobID == "" {
		return actorlayer.Envelope{}, fmt.Errorf("job id is required")
	}
	normalized := payload
	normalized.JobID = trimmedJobID
	normalized.Objective = strings.TrimSpace(normalized.Objective)
	normalized.TransportUserID = strings.TrimSpace(normalized.TransportUserID)
	normalized.DeliveryOptions = deliveryfmt.NormalizeOptions(normalized.DeliveryOptions)
	normalized.MaxIterations = NormalizeMaxIterations(normalized.MaxIterations)
	data, err := actorlayer.MarshalPayload(EnvelopePayload{
		Kind: PayloadKindGoal,
		Goal: &normalized,
	})
	if err != nil {
		return actorlayer.Envelope{}, fmt.Errorf("encode resumed goalkeeper job payload: %w", err)
	}
	meta := baldaexecution.WithSessionIDMeta(baldaexecution.WithJobIDMeta(nil, trimmedJobID), normalized.Locator.SessionID)
	meta[resumeMetaKey] = resumeMetaValue
	return actorlayer.Envelope{
		ID:        uuid.NewString(),
		Namespace: baldaexecution.NamespaceGoalkeeperCommand,
		Kind:      baldaexecution.KindGoal,
		From:      actorlayer.SystemAddress("question"),
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeGoalkeeper, Key: trimmedJobID},
		Meta:      meta,
		Priority:  90,
		DedupeKey: "goal-resume:" + trimmedJobID,
		Payload:   data,
	}, nil
}

// IsResumeEnvelope reports whether a goal command continues an existing run after a question.
func IsResumeEnvelope(env actorlayer.Envelope) bool {
	return strings.TrimSpace(env.Meta[resumeMetaKey]) == resumeMetaValue
}

func EncodeJobPayload(payload JobPayload) (string, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode goalkeeper job payload json: %w", err)
	}
	return string(data), nil
}

func DecodeJobPayload(raw string) (JobPayload, error) {
	var payload JobPayload
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &payload); err != nil {
		return JobPayload{}, fmt.Errorf("decode goalkeeper job payload json: %w", err)
	}
	return payload, nil
}

func QuestionAnsweredEnvelope(jobID string, questionID string, answerText string, answeredAt string) (actorlayer.Envelope, error) {
	return questionEnvelope(jobID, QuestionPayload{
		JobID:      strings.TrimSpace(jobID),
		QuestionID: strings.TrimSpace(questionID),
		Action:     "answered",
		AnswerText: strings.TrimSpace(answerText),
		AnsweredAt: strings.TrimSpace(answeredAt),
	})
}

func QuestionTimedOutEnvelope(jobID string, questionID string, timedOutAt string) (actorlayer.Envelope, error) {
	return questionEnvelope(jobID, QuestionPayload{
		JobID:      strings.TrimSpace(jobID),
		QuestionID: strings.TrimSpace(questionID),
		Action:     "timed_out",
		TimedOutAt: strings.TrimSpace(timedOutAt),
	})
}

func questionEnvelope(jobID string, payload QuestionPayload) (actorlayer.Envelope, error) {
	trimmedJobID := strings.TrimSpace(jobID)
	if trimmedJobID == "" {
		return actorlayer.Envelope{}, fmt.Errorf("job id is required")
	}
	if strings.TrimSpace(payload.QuestionID) == "" {
		return actorlayer.Envelope{}, fmt.Errorf("question id is required")
	}
	data, err := actorlayer.MarshalPayload(EnvelopePayload{
		Kind:     PayloadKindQuestion,
		Question: &payload,
	})
	if err != nil {
		return actorlayer.Envelope{}, fmt.Errorf("encode goalkeeper question payload: %w", err)
	}
	return actorlayer.Envelope{
		ID:        uuid.NewString(),
		Namespace: baldaexecution.NamespaceGoalkeeperCommand,
		Kind:      baldaexecution.KindGoal,
		From:      actorlayer.SystemAddress("question"),
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeGoalkeeper, Key: trimmedJobID},
		Meta:      baldaexecution.WithJobIDMeta(nil, trimmedJobID),
		Priority:  85,
		DedupeKey: "goal-question:" + trimmedJobID + ":" + strings.TrimSpace(payload.QuestionID) + ":" + strings.TrimSpace(payload.Action),
		Payload:   data,
	}, nil
}

func NormalizeMaxIterations(v int) int {
	if v <= 0 {
		return DefaultMaxIterations
	}
	return v
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
