package mattermost

import (
	"context"
	"errors"
	"sync"

	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/rs/zerolog"
)

// recordingProcessor captures everything the ingress hands to the processor.
type recordingProcessor struct {
	mu                sync.Mutex
	inbound           []InboundMessage
	commands          []InboundCommand
	unsupported       []InboundCommand
	inboundResult     turncmd.InboundSettlement
	inboundErr        error
	inboundRetryCount int
	inboundAttempts   int
	inboundDone       chan struct{}
}

func (p *recordingProcessor) ProcessInbound(_ context.Context, msg InboundMessage) (turncmd.InboundSettlement, error) {
	p.mu.Lock()
	p.inbound = append(p.inbound, msg)
	p.inboundAttempts++
	attempt := p.inboundAttempts
	p.mu.Unlock()
	if p.inboundDone != nil {
		select {
		case p.inboundDone <- struct{}{}:
		default:
		}
	}
	if attempt <= p.inboundRetryCount {
		return turncmd.InboundSettlement{Outcome: turncmd.InboundRetry}, errors.New("transient processing failure")
	}
	return p.inboundResult, p.inboundErr
}

func (p *recordingProcessor) HandleCommand(_ context.Context, cmd InboundCommand) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commands = append(p.commands, cmd)
	return nil
}

func (p *recordingProcessor) HandleUnsupportedCommand(_ context.Context, cmd InboundCommand) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unsupported = append(p.unsupported, cmd)
	return nil
}

func (p *recordingProcessor) inboundMessages() []InboundMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]InboundMessage(nil), p.inbound...)
}

func (p *recordingProcessor) commandInvocations() []InboundCommand {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]InboundCommand(nil), p.commands...)
}

func (p *recordingProcessor) unsupportedInvocations() []InboundCommand {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]InboundCommand(nil), p.unsupported...)
}

func newTestIngress(processor InboundProcessor, botUserID, botUsername string) *Ingress {
	ingress := NewIngress(IngressParams{
		Processor: processor,
		Client:    NewClient("http://localhost:8065", "token", botUserID),
		Commands: commandcmd.NewRegistryWithAdvertisements([]commandcmd.Advertisement{{
			Transport: ChannelType,
			Enabled:   true,
			Names:     []string{"locator", "reset", "new", "usage", "auto", "cancel", "goalkeeper", "topic", "close", "start", "user", "skill"},
		}}),
		Enabled:     true,
		BotUserID:   botUserID,
		BotUsername: botUsername,
		Logger:      zerolog.Nop(),
	})
	ingress.threadLookup = func(context.Context, string) (PostThread, error) {
		return PostThread{Posts: map[string]Post{"bot-reply": {UserID: botUserID}}}, nil
	}
	return ingress
}
