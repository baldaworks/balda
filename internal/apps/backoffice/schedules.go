package backoffice

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/baldaworks/balda/internal/apps/backoffice/internal/webui"
	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/internal/apps/balda/users"
	"github.com/google/uuid"
)

const scheduleHistoryPageSize = 20

var scheduleRunRequestKey = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

// SchedulesOperations is Backoffice's port to host-owned schedule policy.
type SchedulesOperations interface {
	InventoryByFilter(ctx context.Context, authority schedulecmd.Authority, filter schedulecmd.InventoryFilter) ([]schedulecmd.Item, error)
	Get(ctx context.Context, id string, authority schedulecmd.Authority) (schedulecmd.Item, error)
	Create(ctx context.Context, request schedulecmd.Create) (schedulecmd.Item, error)
	Update(ctx context.Context, request schedulecmd.Update) (schedulecmd.Item, error)
	SetEnabled(ctx context.Context, request schedulecmd.ChangeSelection) (schedulecmd.Item, error)
	Delete(ctx context.Context, request schedulecmd.Delete) (schedulecmd.Item, error)
	RunNow(ctx context.Context, request schedulecmd.RunNow) (schedulecmd.RunItem, error)
	History(ctx context.Context, id string, beforeAt time.Time, beforeID string, limit int, authority schedulecmd.Authority) ([]schedulecmd.RunItem, error)
	RunDetail(ctx context.Context, scheduleID, runID string, authority schedulecmd.Authority) (schedulecmd.RunDetail, error)
}

// ConfigureSchedulesOperations wires host policy before Backoffice starts.
func (r *Runtime) ConfigureSchedulesOperations(operations SchedulesOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.server != nil || operations == nil {
		return fmt.Errorf("schedule operations must be configured before Backoffice start")
	}
	r.schedules = operations
	return nil
}

func (a *httpApp) schedulesPage(w http.ResponseWriter, r *http.Request) {
	p, _ := security.PrincipalFromContext(r.Context())
	page, err := a.schedulesView(r, p)
	if err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	a.render(w, r, http.StatusOK, webui.TemplateSchedules, page)
}

func (a *httpApp) scheduleBasePage(r *http.Request, p security.Principal) webui.Page {
	return webui.Page{Title: "Schedules · Balda", ViewerUsername: p.User.Username,
		CSRFToken: a.browser.CSRFToken(r), Current: webui.LocationSchedules,
		Navigation: webui.Navigation(users.BackofficeCapabilities(p.User), webui.LocationSchedules)}
}

func (a *httpApp) schedulesView(r *http.Request, p security.Principal) (webui.Page, error) {
	page := a.scheduleBasePage(r, p)
	if a.schedules == nil {
		return page, schedulecmd.ErrUnavailable
	}
	selected, ok := lifecycleSelection(r.URL.Query())
	if !ok {
		return page, schedulecmd.ErrInvalid
	}
	lifecycle := lifecycleView("/schedules", selected)
	if r.Method == http.MethodPost && r.PathValue("schedule_id") == "" ||
		r.Method == http.MethodGet && r.PathValue("schedule_id") == "" && r.URL.Query().Get("new") == "1" {
		page.Title = "Add schedule · Balda"
		page.Schedules = &webui.SchedulesView{Lifecycle: lifecycle, Editor: webui.ProjectScheduleEditor(schedulecmd.Item{}, true)}
		page.Schedules.Editor.Action = lifecyclePath(page.Schedules.Editor.Action, selected)
		return page, nil
	}
	id := r.PathValue("schedule_id")
	if id != "" {
		item, err := a.schedules.Get(r.Context(), id, a.scheduleAuthority(p))
		if err != nil {
			return page, err
		}
		page.Title = item.Definition.ID + " · Schedules · Balda"
		page.Schedules = &webui.SchedulesView{Lifecycle: lifecycle, Editor: webui.ProjectScheduleEditor(item, false)}
		page.Schedules.Editor.Row.DetailPath = lifecyclePath(page.Schedules.Editor.Row.DetailPath, selected)
		page.Schedules.Editor.RunRequestKey = uuid.NewString()
		if r.Method != http.MethodGet {
			return page, nil
		}
		beforeAt, beforeID, err := scheduleHistoryCursor(r.URL.Query())
		if err != nil {
			return page, err
		}
		runs, err := a.schedules.History(r.Context(), id, beforeAt, beforeID, scheduleHistoryPageSize+1, a.scheduleAuthority(p))
		if err != nil {
			return page, err
		}
		if len(runs) > scheduleHistoryPageSize {
			last := runs[scheduleHistoryPageSize-1]
			page.Schedules.Editor.NextHistoryPath = queryPath(page.Schedules.Editor.Row.DetailPath, url.Values{"before_at": {last.RequestedAt.UTC().Format(time.RFC3339Nano)}, "before_id": {last.ID}})
			runs = runs[:scheduleHistoryPageSize]
		}
		for _, run := range runs {
			view := webui.ProjectScheduleRun(run)
			view.DetailPath = queryPath(page.Schedules.Editor.Row.DetailPath, url.Values{"run_id": {run.ID}})
			page.Schedules.Editor.Runs = append(page.Schedules.Editor.Runs, view)
		}
		if runID := r.URL.Query().Get("run_id"); runID != "" {
			detail, err := a.schedules.RunDetail(r.Context(), id, runID, a.scheduleAuthority(p))
			if err != nil {
				return page, err
			}
			page.Schedules.Editor.RunDetail = webui.ProjectScheduleRunDetail(detail)
		}
		page.Schedules.Editor.HistoryLoaded = true
		return page, nil
	}
	view, err := a.scheduleInventory(r, p, selected)
	page.Schedules = view
	return page, err
}

func (a *httpApp) scheduleInventory(r *http.Request, p security.Principal, selected string) (*webui.SchedulesView, error) {
	items, err := a.schedules.InventoryByFilter(r.Context(), a.scheduleAuthority(p), schedulecmd.InventoryFilter(selected))
	if err != nil {
		return nil, err
	}
	view := &webui.SchedulesView{Lifecycle: lifecycleView("/schedules", selected), EmptyMessage: "No schedules match this lifecycle filter."}
	for _, item := range items {
		row := webui.ProjectScheduleRow(item)
		row.DetailPath = lifecyclePath(row.DetailPath, selected)
		view.Rows = append(view.Rows, row)
	}
	return view, nil
}

func scheduleHistoryCursor(query url.Values) (time.Time, string, error) {
	if query.Get("before_at") == "" && query.Get("before_id") == "" {
		return time.Time{}, "", nil
	}
	beforeAt, err := time.Parse(time.RFC3339Nano, query.Get("before_at"))
	if err != nil || beforeAt.IsZero() {
		return time.Time{}, "", schedulecmd.ErrInvalid
	}
	if _, err := uuid.Parse(query.Get("before_id")); err != nil {
		return time.Time{}, "", schedulecmd.ErrInvalid
	}
	return beforeAt.UTC(), query.Get("before_id"), nil
}

func (a *httpApp) scheduleAuthority(p security.Principal) schedulecmd.Authority {
	return schedulecmd.Authority{UserID: p.User.ID, UserVersion: p.User.Version,
		CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion,
		SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}

func (a *httpApp) scheduleMutation(w http.ResponseWriter, r *http.Request) (url.Values, webui.Page, schedulecmd.Authority, bool) {
	form, p, ok := a.browser.AdministratorMutationLimit(w, r, 1<<20)
	if !ok {
		return nil, webui.Page{}, schedulecmd.Authority{}, false
	}
	page, err := a.schedulesView(r, p)
	if err != nil {
		a.scheduleError(w, r, page, err)
		return nil, page, schedulecmd.Authority{}, false
	}
	if editor := page.Schedules.Editor; editor != nil && (editor.Row.ReadOnly || editor.Row.Deleted) {
		a.scheduleError(w, r, page, schedulecmd.ErrForbidden)
		return nil, page, schedulecmd.Authority{}, false
	}
	return form, page, a.scheduleAuthority(p), true
}

func (a *httpApp) scheduleCreate(w http.ResponseWriter, r *http.Request) {
	form, page, authority, ok := a.scheduleMutation(w, r)
	if !ok {
		return
	}
	definition, err := scheduleDefinition(form, form.Get("id"))
	if err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	item, err := a.schedules.Create(r.Context(), schedulecmd.Create{Definition: definition, Authority: authority})
	a.scheduleResult(w, r, page, item, err, false)
}

func (a *httpApp) scheduleUpdate(w http.ResponseWriter, r *http.Request) {
	form, page, authority, ok := a.scheduleMutation(w, r)
	if !ok {
		return
	}
	version, err := scheduleVersion(form)
	if err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	definition, err := scheduleDefinition(form, r.PathValue("schedule_id"))
	if err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	id := r.PathValue("schedule_id")
	item, err := a.schedules.Update(r.Context(), schedulecmd.Update{ID: id, ExpectedVersion: version,
		Definition: definition, Authority: authority})
	a.scheduleResult(w, r, page, item, err, false)
}

func (a *httpApp) scheduleSelection(w http.ResponseWriter, r *http.Request) {
	a.scheduleChange(w, r, false)
}

func (a *httpApp) scheduleDelete(w http.ResponseWriter, r *http.Request) {
	a.scheduleChange(w, r, true)
}

func (a *httpApp) scheduleRunNow(w http.ResponseWriter, r *http.Request) {
	form, p, ok := a.browser.AdministratorMutationLimit(w, r, 1<<20)
	if !ok {
		return
	}
	page, err := a.schedulesView(r, p)
	if err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	request := schedulecmd.RunNow{ID: r.PathValue("schedule_id"), RequestKey: form.Get("request_key"),
		ConfirmDisabled: form.Get("confirm_disabled") == checkedFormValue, Authority: a.scheduleAuthority(p)}
	if scheduleRunRequestKey.MatchString(request.RequestKey) {
		page.Schedules.Editor.RunRequestKey = request.RequestKey
	}
	if form.Get("confirm") != checkedFormValue {
		a.scheduleError(w, r, page, schedulecmd.ErrInvalid)
		return
	}
	_, err = a.schedules.RunNow(r.Context(), request)
	if err != nil {
		if errors.Is(err, schedulecmd.ErrUnavailable) {
			page.Error = &webui.ErrorView{Heading: "Run state unavailable",
				Message: "The run may have been queued. Retry this form with the same request key, or reopen history before starting another run."}
			a.render(w, r, http.StatusServiceUnavailable, webui.TemplateSchedules, page)
			return
		}
		a.scheduleError(w, r, page, err)
		return
	}
	if err := webui.RespondMutationPath(w, r, a.path(page.Schedules.Editor.Row.DetailPath)); err != nil {
		a.scheduleError(w, r, page, schedulecmd.ErrUnavailable)
	}
}

func (a *httpApp) scheduleChange(w http.ResponseWriter, r *http.Request, remove bool) {
	form, page, authority, ok := a.scheduleMutation(w, r)
	if !ok {
		return
	}
	version, err := scheduleVersion(form)
	if err != nil || form.Get("confirm") != checkedFormValue {
		a.scheduleError(w, r, page, schedulecmd.ErrInvalid)
		return
	}
	id := r.PathValue("schedule_id")
	var item schedulecmd.Item
	if remove {
		item, err = a.schedules.Delete(r.Context(), schedulecmd.Delete{ID: id, ExpectedVersion: version, Authority: authority})
	} else {
		item, err = a.schedules.SetEnabled(r.Context(), schedulecmd.ChangeSelection{ID: id,
			ExpectedVersion: version, Enabled: form.Get("enabled") == checkedFormValue, Authority: authority})
	}
	a.scheduleResult(w, r, page, item, err, remove)
}

func scheduleDefinition(form url.Values, id string) (schedulecmd.Definition, error) {
	for _, oldField := range []string{"target_kind", "target_key", "report_to_kind", "report_to_key", "report_kind", "alias"} {
		if _, exists := form[oldField]; exists {
			return schedulecmd.Definition{}, schedulecmd.ErrInvalid
		}
	}
	definition := schedulecmd.Definition{ID: id, Cron: form.Get("cron"), Content: form.Get("content"),
		KeepSession: form.Get("keep_session") == checkedFormValue}
	reportTo := strings.TrimSpace(form.Get("locator"))
	if strings.Contains(reportTo, ":") {
		definition.Locator = reportTo
	} else {
		definition.Alias = reportTo
	}
	return definition, nil
}

func scheduleVersion(form url.Values) (uint64, error) {
	version, err := strconv.ParseUint(strings.TrimSpace(form.Get("expected_version")), 10, 64)
	if err != nil || version == 0 {
		return 0, schedulecmd.ErrInvalid
	}
	return version, nil
}

func (a *httpApp) scheduleResult(w http.ResponseWriter, r *http.Request, page webui.Page, item schedulecmd.Item, err error, remove bool) {
	if err != nil {
		a.scheduleError(w, r, page, err)
		return
	}
	location := a.path("/schedules/" + url.PathEscape(item.Definition.ID))
	if remove {
		location = a.path("/schedules")
	}
	if err := webui.RespondMutationPath(w, r, location); err != nil {
		a.scheduleError(w, r, page, schedulecmd.ErrUnavailable)
	}
}

func (a *httpApp) scheduleError(w http.ResponseWriter, r *http.Request, page webui.Page, err error) {
	status, message := scheduleOperationFailure(err)
	if r.Method == http.MethodPost && !errors.Is(err, schedulecmd.ErrConflict) && !errors.Is(err, schedulecmd.ErrForbidden) && !errors.Is(err, schedulecmd.ErrNotFound) {
		retainScheduleDraft(&page, r.PostForm)
	}
	page.Error = &webui.ErrorView{Heading: "Schedule operation could not complete", Message: message}
	templateName := webui.TemplateSchedules
	if page.Schedules == nil {
		page.Title = "Schedules unavailable · Balda"
		templateName = webui.TemplateError
	}
	a.render(w, r, status, templateName, page)
}

func retainScheduleDraft(page *webui.Page, form url.Values) {
	if page == nil || page.Schedules == nil || page.Schedules.Editor == nil || !form.Has("cron") {
		return
	}
	editor := page.Schedules.Editor
	if editor.New {
		editor.ID = strings.TrimSpace(form.Get("id"))
	} else if version, err := scheduleVersion(form); err == nil {
		editor.Row.Version = version
	}
	editor.Cron = form.Get("cron")
	editor.ReportTo = strings.TrimSpace(form.Get("locator"))
	editor.Content = form.Get("content")
	editor.KeepSession = form.Get("keep_session") == checkedFormValue
}

func scheduleOperationFailure(err error) (int, string) {
	switch {
	case errors.Is(err, schedulecmd.ErrInvalid):
		return http.StatusBadRequest, "Review the schedule ID, five-field UTC cron, destination and content. Enter a public locator or managed alias for the optional destination."
	case errors.Is(err, schedulecmd.ErrForbidden):
		return http.StatusForbidden, "This schedule is read-only or your administrator authority changed."
	case errors.Is(err, schedulecmd.ErrNotFound):
		return http.StatusNotFound, "This schedule is no longer available. Reopen Schedules."
	case errors.Is(err, schedulecmd.ErrConflict):
		return http.StatusConflict, "The schedule changed. Reopen it before trying again."
	default:
		return http.StatusServiceUnavailable, "The operation could not be completed. Reopen Schedules and try again."
	}
}
