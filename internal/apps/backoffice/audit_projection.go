package backoffice

import (
	"context"
	"errors"
	"strings"

	"github.com/baldaworks/balda/internal/apps/backoffice/access"
	"github.com/baldaworks/balda/internal/apps/backoffice/internal/webui"
	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
)

func projectAuditEvents(ctx context.Context, service *access.Service, principal security.Principal, items []usercmd.AuditEvent) ([]webui.AuditView, error) {
	events := make([]webui.AuditView, 0, len(items))
	actor := access.Actor{User: principal.User, SessionID: principal.FamilyID}
	knownUsers := make(map[string]string)
	userName := func(id string) (string, error) {
		if name, ok := knownUsers[id]; ok {
			return name, nil
		}
		user, lookupErr := service.GetUser(ctx, actor, id)
		if errors.Is(lookupErr, usercmd.ErrNotFound) {
			knownUsers[id] = ""
			return "", nil
		}
		if lookupErr != nil {
			return "", lookupErr
		}
		knownUsers[id] = user.DisplayName
		return user.DisplayName, nil
	}
	for _, event := range items {
		view := webui.ProjectAudit(event)
		if name, ok := strings.CutPrefix(event.ActorUserID, "service-account:"); ok && event.Source == "core-service-account" && serviceAccountName.MatchString(name) {
			view.ActorName = "Service account · " + name
			view.ActorServiceAccount = name
			view.ActorUserID = ""
		} else if event.ActorUserID != "" {
			name, lookupErr := userName(event.ActorUserID)
			if lookupErr != nil {
				return nil, lookupErr
			}
			if name != "" {
				view.ActorName = name
			}
		}
		if event.TargetType == usercmd.AuditTargetUser && event.TargetID != "" {
			name, lookupErr := userName(event.TargetID)
			if lookupErr != nil {
				return nil, lookupErr
			}
			if name != "" {
				view.TargetName = name
			}
		}
		events = append(events, view)
	}
	return events, nil
}
