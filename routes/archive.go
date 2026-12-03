package routes

import (
	"net/http"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const archivePath = "/v2/chat-sessions"

type archiveQuery struct {
	Search     string `json:"q"`
	Channel    string `json:"channel"`
	Status     string `json:"status"`
	Cursor     string `json:"cursor"`
	ListCursor string `json:"list_cursor"`
}

func (q *archiveQuery) Rules() validation.Rules {
	return validation.For(q, rule.Field(&q.Search, rule.Max(200)), rule.Field(&q.Channel, rule.Max(40)),
		rule.Field(&q.Status, rule.In("", "active", "ended", "pending", "uncertain")),
		rule.Field(&q.Cursor, rule.Max(2048)), rule.Field(&q.ListCursor, rule.Max(2048)))
}

func (b backend) archiveRoutes(router *routing.Router) {
	router.Get("/chat-sessions", b.archive)
	router.Get("/chat-sessions/{id}", b.archive)
}

func (b backend) archive(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var q archiveQuery
	if err := r.QueryInto(&q); err != nil {
		return archiveError(http.StatusBadRequest, archiveQuery{})
	}
	var result any
	id := r.PathValue("id")
	var err error
	if id == "" {
		result, err = client.ListChatSessions(r, coreapi.ListChatSessionsParams{Q: coreapi.NewOptString(q.Search),
			Channel: coreapi.NewOptString(q.Channel), Status: coreapi.NewOptString(q.Status), Cursor: coreapi.NewOptString(q.Cursor)})
	} else {
		if len(id) > 36 {
			return archiveError(http.StatusBadRequest, q)
		}
		result, err = client.GetChatTranscript(r, coreapi.GetChatTranscriptParams{ID: id,
			Q: coreapi.NewOptString(q.Search), Channel: coreapi.NewOptString(q.Channel), Status: coreapi.NewOptString(q.Status),
			Cursor: coreapi.NewOptString(q.Cursor), ListCursor: coreapi.NewOptString(q.ListCursor)})
	}
	if err != nil {
		return archiveError(http.StatusServiceUnavailable, q)
	}
	switch response := result.(type) {
	case *coreapi.ChatArchivePage:
		return inertia.Render("ChatArchive", inertia.Props{"page": response, "filters": q}).WithHeader("Cache-Control", "no-store")
	case *coreapi.ChatTranscript:
		return inertia.Render("ChatTranscript", inertia.Props{"transcript": response}).WithHeader("Cache-Control", "no-store")
	case *coreapi.ListChatSessionsUnauthorized, *coreapi.GetChatTranscriptUnauthorized:
		return unauthorized(r)
	case *coreapi.ListChatSessionsForbidden, *coreapi.GetChatTranscriptForbidden:
		return web.Abort(http.StatusForbidden).WithHeader("Cache-Control", "no-store")
	case *coreapi.ListChatSessionsBadRequest, *coreapi.GetChatTranscriptBadRequest:
		return archiveError(http.StatusBadRequest, q)
	case *coreapi.GetChatTranscriptNotFound:
		return archiveError(http.StatusNotFound, q)
	default:
		return archiveError(http.StatusServiceUnavailable, q)
	}
}

func archiveError(status int, filters archiveQuery) *web.Response {
	message := "Chat archive is temporarily unavailable. Open Chat sessions to retry."
	switch status {
	case http.StatusBadRequest:
		message = "The session address, filters or pagination cursor are invalid. Open Chat sessions to start again."
	case http.StatusNotFound:
		message = "This archived session was not found."
	}
	return inertia.Render("ChatArchive", inertia.Props{"error": message, "filters": filters}).WithStatus(status).
		WithHeader("Cache-Control", "no-store")
}
