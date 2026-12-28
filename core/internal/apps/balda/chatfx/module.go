package chatfx

import (
	"github.com/baldaworks/balda/core/internal/apps/balda/chatapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/questions"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

// ChatServiceParams specifies dependencies for the conversational ingress service.
type ChatServiceParams struct {
	fx.In

	Archive        chatapp.InputRecorder
	SessionManager *baldasession.Manager
	Dispatcher     chatapp.Dispatcher  `name:"command_ingress"`
	Questions      *questions.Service  `optional:"true"`
	SkillPinner    chatapp.SkillPinner `optional:"true"`
	Logger         zerolog.Logger
}

// NewChatService constructs the canonical chatapp.Handler for the container.
func NewChatService(params ChatServiceParams) (chatapp.Handler, error) {
	var qResolver chatapp.QuestionResolver
	if params.Questions != nil {
		qResolver = NewQuestionAdapter(params.Questions)
	}
	return chatapp.NewService(chatapp.ServiceParams{
		Archive:    params.Archive,
		Sessions:   NewSessionAdapter(params.SessionManager),
		Dispatcher: NewDispatcherAdapter(params.Dispatcher),
		Questions:  qResolver,
		Skills:     params.SkillPinner,
		Logger:     params.Logger,
	})
}

// Module wires conversational ingress into the balda container.
var Module = fx.Module("balda_chatfx",
	fx.Provide(
		NewChatService,
		NewIngressSessionAdapter,
	),
)
