package execution

import "github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"

const (
	ActorTypeSystem     = actorcmd.ActorTypeSystem
	ActorTypeSession    = actorcmd.ActorTypeSession
	ActorTypeJob        = actorcmd.ActorTypeJob
	ActorTypeGoalkeeper = actorcmd.ActorTypeGoalkeeper
	ActorTypeGoal       = actorcmd.ActorTypeGoal
	ActorTypeDelivery   = actorcmd.ActorTypeDelivery
	ActorTypeMemory     = actorcmd.ActorTypeMemory
	ActorTypeCommand    = actorcmd.ActorTypeCommand

	NamespaceHumanInbound      = actorcmd.NamespaceHumanInbound
	NamespaceWebhookInbound    = actorcmd.NamespaceWebhookInbound
	NamespaceScheduleInbound   = actorcmd.NamespaceScheduleInbound
	NamespaceAgentResult       = actorcmd.NamespaceAgentResult
	NamespaceGoalkeeperCommand = actorcmd.NamespaceGoalkeeperCommand
	NamespaceGoalCommand       = actorcmd.NamespaceGoalCommand
	NamespaceJobControl        = actorcmd.NamespaceJobControl
	NamespaceMemoryCommand     = actorcmd.NamespaceMemoryCommand
	NamespaceAutoModeCommand   = actorcmd.NamespaceAutoModeCommand
	NamespaceTelemetry         = actorcmd.NamespaceTelemetry
	NamespaceChatCommand       = actorcmd.NamespaceChatCommand

	KindMessage        = actorcmd.KindMessage
	KindWebhookEvent   = actorcmd.KindWebhookEvent
	KindScheduledJob   = actorcmd.KindScheduledJob
	KindGoal           = actorcmd.KindGoal
	KindCancel         = actorcmd.KindCancel
	KindMemoryRemember = actorcmd.KindMemoryRemember
	KindCommandExecute = actorcmd.KindCommandExecute
)
