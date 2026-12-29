package handlersfx

import (
	"context"
	"strconv"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/telegramref"
)

func (h *telegramInboundHandler) activateBoundPrimary(ctx context.Context, userID int64, locator deliverycmd.Locator) {
	if h.ownerStore == nil {
		return
	}
	var primary bool
	var err error
	if locator.IntegrationID != "" {
		access, lookupErr := h.ownerStore.AccessForIntegration(ctx, locator, strconv.FormatInt(userID, 10))
		primary, err = access.Primary, lookupErr
	} else {
		primary, err = h.ownerStore.IsPrimaryOwnerSubject(ctx, "telegram:"+strconv.FormatInt(userID, 10))
	}
	if err != nil {
		h.logger.Warn().Err(err).Msg("could not check primary session activation")
		return
	}
	if !primary {
		return
	}
	if h.sessionManager == nil {
		if address, ok, err := telegramref.DecodeLocator(locator); ok && err == nil {
			h.setOwner(userID, address.ChatID)
		}
		return
	}
	if err := h.ActivateOwner(ctx, userID, locator); err != nil {
		h.logger.Warn().Err(err).Msg("account connected but primary session activation failed")
	}
}

func telegramBindingSelector(locator deliverycmd.Locator) string {
	if locator.IntegrationID != "" {
		return locator.IntegrationID
	}
	return telegramref.ChannelType
}
