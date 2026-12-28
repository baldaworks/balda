package backoffice

import (
	"context"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

// The regular API never accepts an installation claim.
func (*coreApplication) ClaimSetup(context.Context, *coreapi.SetupClaim) (coreapi.ClaimSetupRes, error) {
	return &coreapi.ClaimSetupConflict{}, nil
}

func (a *coreApplication) GetSetupStatus(context.Context) (coreapi.GetSetupStatusRes, error) {
	if a.quickstart != "" {
		return &coreapi.SetupStatus{State: coreapi.SetupStatusStateReady}, nil
	}
	return &coreapi.GetSetupStatusNotFound{}, nil
}

func (a *coreApplication) GetTransportCapabilities(context.Context) (coreapi.GetTransportCapabilitiesRes, error) {
	inbound := a.quickstart != "simple"
	return &coreapi.TransportCapabilities{TelegramPolling: true, Callbacks: inbound, Webhooks: inbound}, nil
}

func (*coreApplication) GetWebChat(context.Context, coreapi.GetWebChatParams) (coreapi.GetWebChatRes, error) {
	return &coreapi.GetWebChatServiceUnavailable{}, nil
}

func (*coreApplication) SelectWebChatProvider(context.Context, *coreapi.WebChatSelection) (coreapi.SelectWebChatProviderRes, error) {
	return &coreapi.SelectWebChatProviderServiceUnavailable{}, nil
}

func (*coreApplication) SubmitWebChatTurn(context.Context, *coreapi.WebChatInput) (coreapi.SubmitWebChatTurnRes, error) {
	return &coreapi.SubmitWebChatTurnServiceUnavailable{}, nil
}
