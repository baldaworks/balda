package mattermost

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
)

// commandRecorder captures the commands the server forwards.
type commandRecorder struct {
	commands []InboundCommand
	unsup    []InboundCommand
	err      error
}

func (r *commandRecorder) ProcessInbound(context.Context, InboundMessage) (turncmd.InboundSettlement, error) {
	return turncmd.InboundSettlement{}, nil
}

func (r *commandRecorder) HandleCommand(_ context.Context, cmd InboundCommand) error {
	r.commands = append(r.commands, cmd)
	return r.err
}

func (r *commandRecorder) HandleUnsupportedCommand(_ context.Context, cmd InboundCommand) error {
	r.unsup = append(r.unsup, cmd)
	return nil
}

func newTestCommandServer(recorder *commandRecorder) *CommandServer {
	server := NewCommandServer(CommandServerParams{
		Processor: recorder,
		Commands: commandcmd.NewRegistryWithAdvertisements([]commandcmd.Advertisement{{
			Transport: ChannelType,
			Enabled:   true,
			Names:     SupportedCommands(),
		}}),
		Config: CommandServerConfig{Enabled: true, Path: "/mattermost/commands", Token: testCommandToken},
	})
	server.channelLookup = func(context.Context, string) (Channel, error) {
		return Channel{ID: testChannelID, Type: channelTypeDirect}, nil
	}
	return server
}
