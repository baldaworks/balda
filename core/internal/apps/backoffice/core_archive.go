package backoffice

import (
	"context"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
)

type archivePrincipalKey struct{}

func (a *coreApplication) archiveActor(ctx context.Context) (chatarchivecmd.Authority, error) {
	p, ok := ctx.Value(archivePrincipalKey{}).(security.Principal)
	if !ok {
		return chatarchivecmd.Authority{}, security.ErrForbidden
	}
	if a.chatArchive == nil {
		return chatarchivecmd.Authority{}, chatarchivecmd.ErrUnavailable
	}
	return archiveAuthority(p), nil
}

func coreChatSession(row projection.ChatSessionRow) coreapi.ChatSessionSummary {
	return coreapi.ChatSessionSummary{IntegrationID: integrationString(row.IntegrationID), Label: row.Label, Channel: row.Channel, Locator: row.Locator, Title: row.Title, Audience: row.Audience,
		Subdivision: row.Subdivision, SubdivisionLabel: row.SubdivisionLabel, Person: row.Person, Status: row.Status,
		EndReason: row.EndReason, Started: row.Started, Activity: row.Activity, Ended: row.Ended, CoverageStart: row.CoverageStart,
		DetailPath: row.DetailPath, MessageCount: row.MessageCount, Partial: row.Partial}
}

func (a *coreApplication) ListChatSessions(ctx context.Context, params coreapi.ListChatSessionsParams) (coreapi.ListChatSessionsRes, error) {
	actor, err := a.archiveActor(ctx)
	if err != nil {
		return nil, err
	}
	q := chatarchivecmd.BrowseQuery{Query: params.Q.Or(""), Channel: params.Channel.Or(""), Status: params.Status.Or(""), Cursor: params.Cursor.Or("")}
	inventory, err := a.chatArchive.Inventory(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	view := projection.ProjectChatInventory(inventory, q)
	rows := make([]coreapi.ChatSessionSummary, 0, len(view.Rows))
	for _, row := range view.Rows {
		rows = append(rows, coreChatSession(row))
	}
	return &coreapi.ChatArchivePage{Rows: rows, OlderPath: view.OlderPath}, nil
}

func (a *coreApplication) GetChatTranscript(ctx context.Context, params coreapi.GetChatTranscriptParams) (coreapi.GetChatTranscriptRes, error) {
	actor, err := a.archiveActor(ctx)
	if err != nil {
		return nil, err
	}
	q := chatarchivecmd.BrowseQuery{Query: params.Q.Or(""), Channel: params.Channel.Or(""), Status: params.Status.Or(""),
		Cursor: params.Cursor.Or(""), ListCursor: params.ListCursor.Or("")}
	transcript, err := a.chatArchive.Transcript(ctx, params.ID, q.Cursor, actor)
	if err != nil {
		return nil, err
	}
	view := projection.ProjectChatTranscript(transcript, q)
	messages := make([]coreapi.ChatArchiveMessage, 0, len(view.Messages))
	for _, row := range view.Messages {
		attachments := make([]coreapi.ChatArchiveAttachment, 0, len(row.Attachments))
		for _, attachment := range row.Attachments {
			attachments = append(attachments, coreapi.ChatArchiveAttachment{Name: attachment.Name, Kind: attachment.Kind})
		}
		messages = append(messages, coreapi.ChatArchiveMessage{Role: row.Role, Speaker: row.Speaker,
			Principal: row.Principal, Username: row.Username, At: row.At, Text: row.Text, Attachments: attachments})
	}
	return &coreapi.ChatTranscript{Session: coreChatSession(*view.Detail), Messages: messages, BackPath: view.BackPath,
		OlderPath: view.OlderPath, PreviousPath: view.PreviousPath, NextPath: view.NextPath}, nil
}
