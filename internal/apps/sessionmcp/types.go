package sessionmcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noInput struct{}

type SessionLocatorInput struct {
	SessionID   string `json:"session_id" jsonschema:"target session id, e.g. tg-123-0"`
	ChannelType string `json:"channel_type" jsonschema:"channel type, e.g. telegram"`
	AddressKey  string `json:"address_key" jsonschema:"canonical address key, e.g. 12345:0"`
	AddressJSON string `json:"address_json,omitempty" jsonschema:"optional provider address JSON supplied for compatibility; Balda uses the authenticated session address"`
}

// ToolError represents an error from a tool operation.
type ToolError struct {
	Operation string `json:"operation" jsonschema:"tool name that produced the error"`
	Code      string `json:"code" jsonschema:"stable machine-readable error code"`
	Message   string `json:"message" jsonschema:"human-readable error message"`
}

// ToolOutcome represents the result of a tool operation.
type ToolOutcome struct {
	OK    bool       `json:"ok" jsonschema:"true when the tool completed successfully"`
	Error *ToolError `json:"error,omitempty" jsonschema:"error details when ok is false"`
}

type basicOutput struct {
	ToolOutcome
}

// Get input/output

type getKeyInput struct {
	Key string `json:"key" jsonschema:"state key to retrieve"`
}

type getKeyOutput struct {
	ToolOutcome
	Value string `json:"value,omitempty" jsonschema:"stored value for the key"`
	Found bool   `json:"found" jsonschema:"whether the key exists"`
}

// Set input/output

type setKeyInput struct {
	Key   string `json:"key" jsonschema:"state key"`
	Value string `json:"value" jsonschema:"state value (JSON string)"`
}

// Delete input/output

type deleteKeyInput struct {
	Key string `json:"key" jsonschema:"state key to delete"`
}

// List input/output

type listKeysInput struct {
	Prefix string `json:"prefix,omitempty" jsonschema:"optional key prefix filter"`
}

type listKeysOutput struct {
	ToolOutcome
	Keys []string `json:"keys,omitempty" jsonschema:"matching keys"`
}

// GetJSON input/output - returns parsed JSON value

type getJSONInput struct {
	Key string `json:"key" jsonschema:"state key to retrieve as JSON"`
}

type getJSONOutput struct {
	ToolOutcome
	Value interface{} `json:"value,omitempty" jsonschema:"parsed JSON value stored at the key"`
	Found bool        `json:"found" jsonschema:"whether the key exists"`
}

// SetJSON input/output - stores a value as JSON

type setJSONInput struct {
	Key   string      `json:"key" jsonschema:"state key"`
	Value interface{} `json:"value" jsonschema:"value to store as JSON"`
}

// MergeJSON input/output - merges JSON object into existing value

type mergeJSONInput struct {
	Key   string                 `json:"key" jsonschema:"state key (must contain JSON object)"`
	Value map[string]interface{} `json:"value" jsonschema:"fields to merge into existing object"`
}

type mergeJSONOutput struct {
	ToolOutcome
	Merged map[string]interface{} `json:"merged,omitempty" jsonschema:"merged JSON object after applying the update"`
}

// Keyspace input/output - for scoping keys to a session/agent

type keyspaceInput struct {
	Namespace string `json:"namespace" jsonschema:"namespace for key isolation (e.g., session-id or agent-name)"`
	Key       string `json:"key" jsonschema:"key within namespace"`
}

type keyspaceValueInput struct {
	Namespace string `json:"namespace" jsonschema:"namespace for key isolation"`
	Key       string `json:"key" jsonschema:"key within namespace"`
	Value     string `json:"value" jsonschema:"value to store"`
}

type keyspaceJSONInput struct {
	Namespace string      `json:"namespace" jsonschema:"namespace for key isolation"`
	Key       string      `json:"key" jsonschema:"key within namespace"`
	Value     interface{} `json:"value" jsonschema:"value to store as JSON"`
}

type namespaceOnlyInput struct {
	Namespace string `json:"namespace" jsonschema:"namespace to list keys from"`
}

type SessionWaitInput struct {
	Action       string              `json:"action,omitempty" jsonschema:"wait action: schedule, list, or cancel; defaults to schedule"`
	Locator      SessionLocatorInput `json:"locator" jsonschema:"target session locator for the wake-up"`
	Content      string              `json:"content,omitempty" jsonschema:"message or command text to run when the wait wakes"`
	DelaySeconds int                 `json:"delay_seconds,omitempty" jsonschema:"positive delay in seconds before wake-up"`
	JobID        string              `json:"job_id,omitempty" jsonschema:"optional stable wait id"`
	RequestedBy  string              `json:"requested_by,omitempty" jsonschema:"optional requester id for audit metadata"`
	Notify       bool                `json:"notify,omitempty" jsonschema:"whether to send an acknowledgement message to the session when the wait is scheduled"`
}

type sessionWaitOutput struct {
	ToolOutcome
	Accepted bool                  `json:"accepted,omitempty" jsonschema:"true when action=schedule and the wait command was published successfully"`
	Deleted  bool                  `json:"deleted,omitempty" jsonschema:"true when the wait job existed and was deleted"`
	Message  string                `json:"message,omitempty" jsonschema:"human-readable status message"`
	Items    []SessionWaitListItem `json:"items,omitempty" jsonschema:"scheduled wait jobs for the locator"`
}

type SessionWaitListItem struct {
	JobID        string `json:"job_id" jsonschema:"wait job id"`
	Content      string `json:"content" jsonschema:"message or command text to run when the wait wakes"`
	Status       string `json:"status" jsonschema:"scheduled job status"`
	ScheduleSpec string `json:"schedule_spec" jsonschema:"schedule mode specification"`
	Timezone     string `json:"timezone" jsonschema:"scheduled job timezone"`
	NextRunAt    string `json:"next_run_at,omitempty" jsonschema:"next scheduled run time in RFC3339"`
	CreatedAt    string `json:"created_at,omitempty" jsonschema:"creation time in RFC3339"`
	UpdatedAt    string `json:"updated_at,omitempty" jsonschema:"last update time in RFC3339"`
	LastError    string `json:"last_error,omitempty" jsonschema:"last execution error if any"`
}

type SessionWaitService interface {
	ScheduleSessionWait(ctx context.Context, req *mcp.CallToolRequest, in SessionWaitInput) error
	ListSessionWaits(ctx context.Context, req *mcp.CallToolRequest, locator SessionLocatorInput) ([]SessionWaitListItem, error)
	CancelSessionWait(ctx context.Context, req *mcp.CallToolRequest, locator SessionLocatorInput, jobID string) (bool, error)
}

type SessionQuestionOption struct {
	ID    string `json:"id" jsonschema:"stable option identifier returned when the option is chosen"`
	Label string `json:"label" jsonschema:"human-readable option label shown to the user"`
}

type SessionQuestionInput struct {
	Locator         SessionLocatorInput     `json:"locator" jsonschema:"target session locator for the question delivery"`
	Prompt          string                  `json:"prompt" jsonschema:"question text to deliver to the session"`
	Options         []SessionQuestionOption `json:"options,omitempty" jsonschema:"structured options rendered as transport-native buttons when available"`
	DefaultOptionID string                  `json:"default_option_id,omitempty" jsonschema:"optional option id to apply automatically after timeout"`
	AllowFreeText   bool                    `json:"allow_free_text,omitempty" jsonschema:"whether the user may answer with arbitrary text instead of only choosing an option"`
	TimeoutSeconds  int                     `json:"timeout_seconds,omitempty" jsonschema:"positive timeout in seconds before the question settles"`
	RequestedBy     string                  `json:"requested_by,omitempty" jsonschema:"optional requester user id used to restrict who may answer private questions"`
	Private         bool                    `json:"private,omitempty" jsonschema:"whether the question should be targeted privately to requested_by when supported"`
	Metadata        map[string]string       `json:"metadata,omitempty" jsonschema:"optional metadata for downstream question clients"`
}

type SessionQuestionOutput struct {
	ToolOutcome
	QuestionID string `json:"question_id,omitempty" jsonschema:"created question id"`
	OptionID   string `json:"option_id,omitempty" jsonschema:"selected option id when the question settled via structured choice"`
	Text       string `json:"text,omitempty" jsonschema:"free-text or selected option label returned by the user"`
	Source     string `json:"source,omitempty" jsonschema:"settlement source such as user, default, timeout, or delivery_failed"`
	TimedOut   bool   `json:"timed_out,omitempty" jsonschema:"true when the question timed out without a user answer"`
	Canceled   bool   `json:"canceled,omitempty" jsonschema:"true when the question was canceled or could not be completed interactively"`
}

type SessionQuestionService interface {
	StartSessionQuestion(ctx context.Context, req *mcp.CallToolRequest, in SessionQuestionInput) (SessionQuestionOutput, error)
}

type SessionAttachmentSourceInput struct {
	Engine    string `json:"engine" jsonschema:"attachment source engine; currently local"`
	LocalPath string `json:"local_path,omitempty" jsonschema:"local filesystem path for a staged attachment"`
	BlobStore string `json:"blob_store,omitempty" jsonschema:"reserved blob store identifier for future use"`
	BlobKey   string `json:"blob_key,omitempty" jsonschema:"reserved blob object key for future use"`
}

type SessionAttachmentItemInput struct {
	Kind     string                       `json:"kind" jsonschema:"attachment kind: photo or document"`
	Source   SessionAttachmentSourceInput `json:"source" jsonschema:"attachment source descriptor"`
	Caption  string                       `json:"caption,omitempty" jsonschema:"optional attachment caption"`
	FileName string                       `json:"file_name,omitempty" jsonschema:"optional file name for documents"`
	MIMEType string                       `json:"mime_type,omitempty" jsonschema:"optional MIME type metadata"`
}

type SessionSendAttachmentsInput struct {
	Locator     SessionLocatorInput          `json:"locator" jsonschema:"target session locator for attachment delivery"`
	Text        string                       `json:"text,omitempty" jsonschema:"optional text message to send before attachments"`
	Attachments []SessionAttachmentItemInput `json:"attachments,omitempty" jsonschema:"attachments to send"`
	RequestedBy string                       `json:"requested_by,omitempty" jsonschema:"optional requester id for audit/debug metadata"`
}

type SessionSendAttachmentsOutput struct {
	ToolOutcome
	Sent    bool   `json:"sent,omitempty" jsonschema:"true when the attachment deliveries were published successfully"`
	Count   int    `json:"count,omitempty" jsonschema:"number of attachment deliveries published"`
	HasText bool   `json:"has_text,omitempty" jsonschema:"true when a leading text message was also published"`
	Message string `json:"message,omitempty" jsonschema:"human-readable status message"`
}

type SessionSendAttachmentService interface {
	SendSessionAttachments(ctx context.Context, req *mcp.CallToolRequest, in SessionSendAttachmentsInput) (SessionSendAttachmentsOutput, error)
}

type SessionProgressInput struct {
	Text           string `json:"text" jsonschema:"visible progress text"`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"stable caller key for this progress update"`
}

type SessionProgressOutput struct {
	ToolOutcome
	Accepted    bool   `json:"accepted" jsonschema:"true when the progress effect was durably accepted"`
	ProgressID  string `json:"progress_id,omitempty" jsonschema:"stable progress identity derived by Balda"`
	Disposition string `json:"disposition,omitempty" jsonschema:"delivered for conversation sessions or recorded for service sessions"`
}

type SessionProgressService interface {
	ReportSessionProgress(ctx context.Context, req *mcp.CallToolRequest, in SessionProgressInput) (SessionProgressOutput, error)
}
