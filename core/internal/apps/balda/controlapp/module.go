package controlapp

import (
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	baldajobs "github.com/baldaworks/balda/core/internal/apps/balda/jobs"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

var Module = fx.Module("balda_controlapp",
	fx.Provide(
		fx.Annotate(
			func(s *baldajobs.JobLifecycleService) JobLifecycle { return s },
		),
		fx.Annotate(
			func(store baldastate.ScheduledJobStore) ScheduledJobs { return store },
		),
		NewSessionWorkCanceller,
		NewCommandDispatcher,
		fx.Annotate(
			func(c *SessionWorkCanceller) appports.SessionWorkCanceller { return c },
		),
		fx.Annotate(
			func(params struct {
				fx.In

				TurnQueue     appports.TurnQueue
				Dispatcher    actortransport.Dispatcher
				JobLifecycle  JobLifecycle
				ScheduledJobs ScheduledJobs `optional:"true"`
				JobRuns       JobRuns
				Logger        zerolog.Logger
			}) *Service {
				return New(
					params.TurnQueue,
					params.Dispatcher,
					params.JobLifecycle,
					params.ScheduledJobs,
					params.JobRuns,
					params.Logger.With().Str("component", "balda.controlapp").Logger(),
				)
			},
		),
	),
)
