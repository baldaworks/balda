package routes

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const (
	skillsPath = "/v2/skills"
	// The Core source fetch permits two minutes plus review and response encoding.
	skillOperationTimeout = 2*time.Minute + 5*time.Second
)

type skillFilters struct {
	Ownership string `json:"ownership"`
	Search    string `json:"q"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *skillFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Ownership, rule.In("all", "managed", "plugin", "unmanaged")),
		rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func (f skillFilters) query() url.Values {
	query := url.Values{}
	if f.Ownership != "all" {
		query.Set("ownership", f.Ownership)
	}
	if f.Search != "" {
		query.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		query.Set("sort", f.Sort)
	}
	return query
}

func (f skillFilters) pageQuery() url.Values {
	query := f.query()
	if f.Page > 1 {
		query.Set("page", strconv.Itoa(f.Page))
	}
	return query
}

func readSkillFilters(r *web.Request) (skillFilters, error) {
	f := skillFilters{Ownership: "all", Sort: "asc", Page: 1}
	err := r.QueryInto(&f)
	return f, err
}

func (b backend) skillRoutes(router *routing.Router) {
	router.Get("/skills", b.skillList)
	router.Get("/skills/install", b.skillList)
	router.Get("/skills/managed/{id}", b.skillManaged)
	router.Get("/skills/contributions/{id}", b.skillContribution)
	router.Post("/skills/review", b.skillReview)
	router.Post("/skills/accept", b.skillAccept)
	router.Post("/skills/managed/{id}/selection", b.skillChange)
	router.Post("/skills/refresh", b.skillRefresh)
	router.Post("/skills/retry-publication", b.skillRetry)
}

func (b backend) skillList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := readSkillFilters(r)
	if err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListSkills(r, coreapi.ListSkillsParams{
		Ownership: coreapi.NewOptListSkillsOwnership(coreapi.ListSkillsOwnership(f.Ownership)), Q: coreapi.NewOptString(f.Search),
		Sort: coreapi.NewOptListSkillsSort(coreapi.ListSkillsSort(f.Sort)), Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size),
	})
	page, ok := res.(*coreapi.SkillPage)
	if !ok || err != nil {
		return skillReadError(r, res, err)
	}
	if r.URL.Path == skillsPath+"/install" {
		return inertia.Render("Skill", inertia.Props{"metadata": page.Metadata, "csrf": r.Session().Token(),
			"list": (&url.URL{Path: skillsPath, RawQuery: f.pageQuery().Encode()}).String()})
	}
	pager := pagination.New(page.Items, page.Total, pagination.Page{
		URL: &url.URL{Path: skillsPath}, Number: f.Page, Size: size,
	}).Appends(f.query())
	return inertia.Render("Skills", inertia.Props{
		"rows": page.Items, "total": page.Total, "metadata": page.Metadata, "filters": f, "query": f.pageQuery().Encode(),
		"previous": pager.PreviousPageURL(), "next": pager.NextPageURL(),
		"installPath": (&url.URL{Path: skillsPath + "/install", RawQuery: f.pageQuery().Encode()}).String(),
	})
}

func (b backend) skillManaged(r *web.Request) *web.Response {
	return b.skillDetail(r, true)
}

func (b backend) skillContribution(r *web.Request) *web.Response {
	return b.skillDetail(r, false)
}

func (b backend) skillDetail(r *web.Request, managed bool) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := readSkillFilters(r)
	if err != nil {
		return web.Fail(err)
	}
	id := r.PathValue("id")
	var res any
	if managed {
		res, err = client.GetManagedSkill(r, coreapi.GetManagedSkillParams{ID: id})
	} else {
		res, err = client.GetSkillContribution(r, coreapi.GetSkillContributionParams{ID: id})
	}
	if detail, ok := res.(*coreapi.SkillDetail); ok && err == nil {
		return inertia.Render("Skill", inertia.Props{"skill": &detail.Row, "metadata": &detail.Metadata,
			"csrf": r.Session().Token(), "list": (&url.URL{Path: skillsPath, RawQuery: f.pageQuery().Encode()}).String()})
	}
	return skillReadError(r, res, err)
}

type skillReviewInput struct {
	ExpectedState string `json:"expected_state"`
	ManagedID     string `json:"managed_id"`
	Source        string `json:"source"`
	Ref           string `json:"ref"`
	Path          string `json:"path"`
}

func (b backend) skillReview(r *web.Request) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, skillOperationTimeout)
	if fail != nil {
		return fail
	}
	var input skillReviewInput
	if err := r.BindInto(&input); err != nil {
		return web.JSON(inertia.Props{"message": skillMessage(http.StatusBadRequest)}).
			WithStatus(http.StatusBadRequest).WithHeader("Cache-Control", "no-store")
	}
	req := &coreapi.SkillReviewRequest{ExpectedState: input.ExpectedState}
	if input.ManagedID != "" {
		req.ManagedID.SetTo(input.ManagedID)
	} else {
		req.Source.SetTo(input.Source)
		req.Ref.SetTo(input.Ref)
		req.Path.SetTo(input.Path)
	}
	res, err := client.ReviewSkill(r, req)
	if candidate, ok := res.(*coreapi.SkillCandidate); ok && err == nil {
		return web.JSON(candidate).WithHeader("Cache-Control", "no-store")
	}
	status := skillStatus(res, err)
	if status == http.StatusUnauthorized {
		return unauthorized(r)
	}
	return web.JSON(inertia.Props{"message": skillMessage(status)}).WithStatus(status).WithHeader("Cache-Control", "no-store")
}

type skillAcceptInput struct {
	Handle    string `json:"handle"`
	ManagedID string `json:"managed_id"`
}

func (b backend) skillAccept(r *web.Request) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, skillOperationTimeout)
	if fail != nil {
		return fail
	}
	var input skillAcceptInput
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(skillsPath+"/install").WithError("skill", skillMessage(http.StatusBadRequest))
	}
	recovery := skillsPath + "/install"
	if input.ManagedID != "" {
		recovery = skillsPath + "/managed/" + url.PathEscape(input.ManagedID)
	}
	res, err := client.AcceptSkill(r, &coreapi.SkillAcceptRequest{Handle: input.Handle})
	return skillMutationResult(r, recovery, res, err)
}

func (b backend) skillChange(r *web.Request) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, skillOperationTimeout)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	path := skillsPath + "/managed/" + url.PathEscape(id)
	var input coreapi.SkillChangeRequest
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(path).WithError("skill", skillMessage(http.StatusBadRequest))
	}
	res, err := client.ChangeSkill(r, &input, coreapi.ChangeSkillParams{ID: id})
	return skillMutationResult(r, path, res, err)
}

func (b backend) skillRefresh(r *web.Request) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, skillOperationTimeout)
	if fail != nil {
		return fail
	}
	var input coreapi.SkillExpectedState
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(skillsPath).WithError("skill", skillMessage(http.StatusBadRequest))
	}
	res, err := client.RefreshSkills(r, &input)
	return skillMutationResult(r, skillsPath, res, err)
}

func (b backend) skillRetry(r *web.Request) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, skillOperationTimeout)
	if fail != nil {
		return fail
	}
	res, err := client.RetrySkillPublication(r)
	return skillMutationResult(r, skillsPath, res, err)
}

func skillMutationResult(r *web.Request, recovery string, res any, err error) *web.Response {
	if outcome, ok := res.(*coreapi.SkillOutcome); ok && err == nil {
		path := skillsPath
		if strings.HasPrefix(outcome.Path, "/skills/") {
			path = "/v2" + outcome.Path
		}
		if outcome.Pending {
			return web.Redirect(path).WithError("skill", "The selection was saved. Recover publication to activate it in the catalog.")
		}
		return web.Redirect(path)
	}
	status := skillStatus(res, err)
	switch status {
	case http.StatusUnauthorized:
		return unauthorized(r)
	case http.StatusForbidden:
		return web.Abort(status)
	case http.StatusConflict:
		return web.Redirect(recovery).WithError("conflict", skillMessage(status))
	default:
		return web.Redirect(recovery).WithError("skill", skillMessage(status))
	}
}

func skillReadError(r *web.Request, res any, err error) *web.Response {
	status := skillStatus(res, err)
	if status == http.StatusUnauthorized {
		return unauthorized(r)
	}
	return web.Abort(status)
}

func skillStatus(result any, err error) int {
	if err != nil {
		return http.StatusServiceUnavailable
	}
	switch result.(type) {
	case *coreapi.ListSkillsUnauthorized, *coreapi.GetManagedSkillUnauthorized, *coreapi.GetSkillContributionUnauthorized,
		*coreapi.ReviewSkillUnauthorized, *coreapi.AcceptSkillUnauthorized, *coreapi.ChangeSkillUnauthorized,
		*coreapi.RefreshSkillsUnauthorized, *coreapi.RetrySkillPublicationUnauthorized:
		return http.StatusUnauthorized
	case *coreapi.ListSkillsForbidden, *coreapi.GetManagedSkillForbidden, *coreapi.GetSkillContributionForbidden,
		*coreapi.ReviewSkillForbidden, *coreapi.AcceptSkillForbidden, *coreapi.ChangeSkillForbidden,
		*coreapi.RefreshSkillsForbidden, *coreapi.RetrySkillPublicationForbidden:
		return http.StatusForbidden
	case *coreapi.GetManagedSkillNotFound, *coreapi.GetSkillContributionNotFound, *coreapi.ReviewSkillNotFound,
		*coreapi.AcceptSkillNotFound, *coreapi.ChangeSkillNotFound:
		return http.StatusNotFound
	case *coreapi.ReviewSkillConflict, *coreapi.AcceptSkillConflict, *coreapi.ChangeSkillConflict,
		*coreapi.RefreshSkillsConflict, *coreapi.RetrySkillPublicationConflict:
		return http.StatusConflict
	case *coreapi.ListSkillsBadRequest, *coreapi.GetManagedSkillBadRequest, *coreapi.GetSkillContributionBadRequest,
		*coreapi.ReviewSkillBadRequest, *coreapi.AcceptSkillBadRequest, *coreapi.ChangeSkillBadRequest, *coreapi.RefreshSkillsBadRequest:
		return http.StatusBadRequest
	default:
		return http.StatusServiceUnavailable
	}
}

func skillMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Review the source, ref and skill path, or confirm the requested action."
	case http.StatusForbidden:
		return "Your administrator authority changed. Reopen Skills or sign in again."
	case http.StatusNotFound:
		return "This skill is no longer available."
	case http.StatusConflict:
		return "The catalog or source changed, or the review expired. Reopen current Skills and review it again."
	default:
		return "The operation could not be confirmed. Check Skills before retrying."
	}
}
