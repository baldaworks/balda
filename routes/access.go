package routes

import (
	"net/http"
	"net/url"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const accessPath = "/v2/access"
const accessUsers = accessPath + "/users"

type accessFilters struct {
	Search string `json:"q"`
	Role   string `json:"role"`
	Status string `json:"status"`
	Sort   string `json:"sort"`
	Page   int    `json:"page"`
}

func (f *accessFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Search, rule.Max(100)),
		rule.Field(&f.Role, rule.In("administrator", "operator")),
		rule.Field(&f.Status, rule.In("active", "disabled")),
		rule.Field(&f.Sort, rule.In("asc", "desc")),
		rule.Field(&f.Page, rule.Min(1)),
	)
}

func (b backend) accessRoutes(router *routing.Router) {
	router.Get("/access", b.accessList)
	router.Get("/access/new", b.accessNew)
	router.Get("/access/users/{user_id}", b.accessDetail)
	router.Get("/access/users/{user_id}/invitations/{channel}", b.accessDetail)
	router.Post("/access/users", b.accessCreate)
	router.Post("/access/users/{user_id}", b.accessUpdate)
	router.Post("/access/users/{user_id}/credential", b.accessReset)
	router.Post("/access/users/{user_id}/bindings/{binding_id}/remove", b.accessRemoveBinding)
	router.Post("/access/users/{user_id}/sessions/{session_id}/revoke", b.accessRevokeSession)
	router.Post("/access/users/{user_id}/invitations/{channel}", b.accessIssueInvitation)
	router.Post("/access/users/{user_id}/invitations/{channel}/{invitation_id}/cancel", b.accessCancelInvitation)
	router.Post("/access/users/{user_id}/channels/{channel}/refresh", b.accessRefreshChannel)
}

func (b backend) accessList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	filters := accessFilters{Sort: "asc", Page: 1}
	if err := r.QueryInto(&filters); err != nil {
		return web.Fail(err)
	}
	const size = 10
	params := coreapi.ListAccessUsersParams{
		Q: coreapi.NewOptString(filters.Search), Sort: coreapi.NewOptListAccessUsersSort(coreapi.ListAccessUsersSort(filters.Sort)),
		Page: coreapi.NewOptInt(filters.Page), PerPage: coreapi.NewOptInt(size),
	}
	if filters.Role != "" {
		params.Role.SetTo(coreapi.AccessRole(filters.Role))
	}
	if filters.Status != "" {
		params.Status.SetTo(coreapi.AccessStatus(filters.Status))
	}
	res, err := client.ListAccessUsers(r, params)
	if page, ok := res.(*coreapi.AccessUserPage); ok && err == nil {
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: accessPath}, Number: filters.Page, Size: size,
		}).Appends(url.Values{"q": {filters.Search}, "role": {filters.Role}, "status": {filters.Status}, "sort": {filters.Sort}})
		return inertia.Render("Access", inertia.Props{"users": page.Items, "total": page.Total,
			"filters": filters, "previous": pager.PreviousPageURL(), "next": pager.NextPageURL()})
	}
	switch status := accessStatus(res, err); status {
	case http.StatusUnauthorized:
		return unauthorized(r)
	default:
		return web.Abort(status)
	}
}

func (b backend) accessNew(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := client.ListAccessUsers(r, coreapi.ListAccessUsersParams{PerPage: coreapi.NewOptInt(1)})
	if _, ok := res.(*coreapi.AccessUserPage); ok && err == nil {
		return inertia.Render("AccessNew")
	}
	if status := accessStatus(res, err); status == http.StatusUnauthorized {
		return unauthorized(r)
	} else {
		return web.Abort(status)
	}
}

func accessUserLocation(r *web.Request) string {
	return accessUsers + "/" + url.PathEscape(r.PathValue("user_id"))
}

func (b backend) accessDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	params := coreapi.GetAccessUserParams{UserID: r.PathValue("user_id")}
	if after := r.URL.Query().Get("after_session"); after != "" {
		params.AfterSession.SetTo(after)
	}
	res, err := client.GetAccessUser(r, params)
	if user, ok := res.(*coreapi.AccessUserDetails); ok && err == nil {
		if channel := r.PathValue("channel"); channel != "" {
			for _, configured := range user.Channels {
				if configured.Channel == channel {
					return web.Redirect(accessUserLocation(r))
				}
			}
			return web.Abort(http.StatusNotFound)
		}
		props := inertia.Props{
			"user": user.User, "own": user.Own, "channels": user.Channels,
			"sessions": projectSessions(user.Sessions), "csrf": r.Session().Token(),
		}
		if next := user.NextSession.Or(""); next != "" {
			props["nextSession"] = accessUserLocation(r) + "?after_session=" + url.QueryEscape(next)
		}
		return inertia.Render("AccessUser", props)
	}
	if status := accessStatus(res, err); status == http.StatusUnauthorized {
		return unauthorized(r)
	} else {
		return web.Abort(status)
	}
}

func (b backend) accessCreate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input coreapi.CreateAccessUserRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(accessPath+"/new", err)
	}
	res, err := client.CreateAccessUser(r, &input)
	if created, ok := res.(*coreapi.AccessUser); ok && err == nil {
		return web.Redirect(accessUsers + "/" + url.PathEscape(created.ID))
	}
	return accessMutationError(r, accessPath+"/new", res, err)
}

func (b backend) accessUpdate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := accessUserLocation(r)
	var input coreapi.UpdateAccessUserRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.UpdateAccessUser(r, &input, coreapi.UpdateAccessUserParams{UserID: r.PathValue("user_id")})
	if _, ok := res.(*coreapi.AccessUser); ok && err == nil {
		return web.Redirect(location)
	}
	return accessMutationError(r, location, res, err)
}

func (b backend) accessReset(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := accessUserLocation(r)
	var input coreapi.ResetAccessCredentialRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.ResetAccessCredential(r, &input, coreapi.ResetAccessCredentialParams{UserID: r.PathValue("user_id")})
	if _, ok := res.(*coreapi.ResetAccessCredentialNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return accessMutationError(r, location, res, err)
}

func (b backend) accessRemoveBinding(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := accessUserLocation(r)
	var input coreapi.RemoveAccessBindingRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.RemoveAccessBinding(r, &input, coreapi.RemoveAccessBindingParams{
		UserID: r.PathValue("user_id"), BindingID: r.PathValue("binding_id"),
	})
	if _, ok := res.(*coreapi.RemoveAccessBindingNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return accessMutationError(r, location, res, err)
}

func (b backend) accessRevokeSession(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := accessUserLocation(r)
	var input coreapi.RevokeAccountSessionRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.RevokeAccessSession(r, &input, coreapi.RevokeAccessSessionParams{
		UserID: r.PathValue("user_id"), SessionID: r.PathValue("session_id"),
	})
	if _, ok := res.(*coreapi.RevokeAccessSessionNoContent); ok && err == nil {
		if input.ConfirmCurrent {
			return unauthorized(r)
		}
		return web.Redirect(location)
	}
	return accessMutationError(r, location, res, err)
}

func invalidAccessInput(location string, err error) *web.Response {
	if invalid, ok := err.(*web.InputError); ok {
		return web.Redirect(location).WithErrors(invalid)
	}
	return web.Abort(http.StatusBadRequest)
}

func accessStatus(res any, err error) int {
	if err != nil {
		return http.StatusServiceUnavailable
	}
	switch res.(type) {
	case *coreapi.ListAccessUsersUnauthorized, *coreapi.GetAccessUserUnauthorized, *coreapi.CreateAccessUserUnauthorized,
		*coreapi.UpdateAccessUserUnauthorized, *coreapi.ResetAccessCredentialUnauthorized, *coreapi.RemoveAccessBindingUnauthorized,
		*coreapi.RevokeAccessSessionUnauthorized, *coreapi.IssueAccessInvitationUnauthorized,
		*coreapi.CancelAccessInvitationUnauthorized, *coreapi.RefreshAccessBindingChannelUnauthorized:
		return http.StatusUnauthorized
	case *coreapi.ListAccessUsersForbidden, *coreapi.GetAccessUserForbidden, *coreapi.CreateAccessUserForbidden,
		*coreapi.UpdateAccessUserForbidden, *coreapi.ResetAccessCredentialForbidden, *coreapi.RemoveAccessBindingForbidden,
		*coreapi.RevokeAccessSessionForbidden, *coreapi.IssueAccessInvitationForbidden,
		*coreapi.CancelAccessInvitationForbidden, *coreapi.RefreshAccessBindingChannelForbidden:
		return http.StatusForbidden
	case *coreapi.GetAccessUserNotFound, *coreapi.UpdateAccessUserNotFound, *coreapi.ResetAccessCredentialNotFound,
		*coreapi.RemoveAccessBindingNotFound, *coreapi.RevokeAccessSessionNotFound, *coreapi.IssueAccessInvitationNotFound,
		*coreapi.CancelAccessInvitationNotFound, *coreapi.RefreshAccessBindingChannelNotFound:
		return http.StatusNotFound
	case *coreapi.ListAccessUsersBadRequest, *coreapi.GetAccessUserBadRequest, *coreapi.CreateAccessUserBadRequest,
		*coreapi.UpdateAccessUserBadRequest, *coreapi.ResetAccessCredentialBadRequest, *coreapi.RemoveAccessBindingBadRequest,
		*coreapi.RevokeAccessSessionBadRequest, *coreapi.IssueAccessInvitationBadRequest,
		*coreapi.CancelAccessInvitationBadRequest, *coreapi.RefreshAccessBindingChannelBadRequest:
		return http.StatusBadRequest
	case *coreapi.CreateAccessUserConflict, *coreapi.UpdateAccessUserConflict, *coreapi.ResetAccessCredentialConflict,
		*coreapi.RemoveAccessBindingConflict, *coreapi.RevokeAccessSessionConflict, *coreapi.IssueAccessInvitationConflict,
		*coreapi.CancelAccessInvitationConflict, *coreapi.RefreshAccessBindingChannelConflict:
		return http.StatusConflict
	default:
		return http.StatusServiceUnavailable
	}
}

func accessMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Review the required fields and confirmation."
	case http.StatusConflict:
		return "The user, session or invitation changed, or this action would remove required administrator access. Review the current values."
	case http.StatusForbidden:
		return "Administrator permission is required."
	case http.StatusNotFound:
		return "This record is no longer available."
	default:
		return "Access management is temporarily unavailable."
	}
}

func accessMutationError(r *web.Request, location string, res any, err error) *web.Response {
	status := accessStatus(res, err)
	switch status {
	case http.StatusUnauthorized:
		return unauthorized(r)
	case http.StatusForbidden, http.StatusNotFound:
		return web.Abort(status)
	default:
		return web.Redirect(location).WithError("access", accessMessage(status))
	}
}

func (b backend) accessIssueInvitation(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input coreapi.IssueAccessInvitationRequest
	if err := r.BindInto(&input); err != nil {
		return web.JSON(inertia.Props{"message": accessMessage(http.StatusBadRequest)}).WithStatus(http.StatusBadRequest)
	}
	res, err := client.IssueAccessInvitation(r, &input, coreapi.IssueAccessInvitationParams{
		UserID: r.PathValue("user_id"), Channel: r.PathValue("channel"),
	})
	if reveal, ok := res.(*coreapi.AccessInvitationReveal); ok && err == nil {
		return web.JSON(reveal).WithStatus(http.StatusCreated).WithHeader("Cache-Control", "no-store")
	}
	status := accessStatus(res, err)
	return web.JSON(inertia.Props{"message": accessMessage(status)}).WithStatus(status)
}

func (b backend) accessCancelInvitation(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := accessUserLocation(r)
	var input coreapi.CancelAccessInvitationRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.CancelAccessInvitation(r, &input, coreapi.CancelAccessInvitationParams{
		UserID: r.PathValue("user_id"), Channel: r.PathValue("channel"), InvitationID: r.PathValue("invitation_id"),
	})
	if _, ok := res.(*coreapi.CancelAccessInvitationNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return accessMutationError(r, location, res, err)
}

func (b backend) accessRefreshChannel(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := accessUserLocation(r)
	res, err := client.RefreshAccessBindingChannel(r, coreapi.RefreshAccessBindingChannelParams{Channel: r.PathValue("channel")})
	if _, ok := res.(*coreapi.RefreshAccessBindingChannelNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return accessMutationError(r, location, res, err)
}
