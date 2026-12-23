package providerapp

import "go.uber.org/fx"

// Module provides the command-neutral provider-switch application service.
var Module = fx.Module("balda-providerapp",
	fx.Provide(New),
)
