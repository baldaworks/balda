package backoffice

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/baldaworks/balda/internal/apps/backoffice/internal/webui"
)

func TestScheduleListNavigation(t *testing.T) {
	req := httptest.NewRequest("GET", "/prefix/v2/schedules?sort=desc&lifecycle=all", nil)
	q, err := readScheduleListQuery(req)
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]webui.ScheduleRow, 21)
	for i := range rows {
		rows[i].ID = fmt.Sprintf("job-%02d", i)
	}
	view := webui.SchedulesView{Rows: rows, Lifecycle: lifecycleView("/schedules", q.Lifecycle)}
	if err := paginateSchedules(req.URL, &view, q); err != nil {
		t.Fatal(err)
	}
	if len(view.Rows) != 20 || view.Rows[0].ID != "job-20" || view.Controls.Previous != "" {
		t.Fatalf("unexpected first page: %+v", view)
	}
	next := httptest.NewRequest("GET", view.Controls.Next, nil)
	q, err = readScheduleListQuery(next)
	if err != nil || next.URL.Path != req.URL.Path || q.Page != 2 || q.Sort != "desc" || q.Lifecycle != "all" {
		t.Fatalf("invalid next link %s: %v", next.URL, err)
	}
	view.Rows = rows
	if err := paginateSchedules(next.URL, &view, q); err != nil {
		t.Fatal(err)
	}
	if len(view.Rows) != 1 || view.Rows[0].ID != "job-00" || view.Controls.Next != "" || view.Controls.Previous == "" {
		t.Fatalf("unexpected last page: %+v", view)
	}
}

func TestScheduleListFormFallsBackToDefaults(t *testing.T) {
	for _, raw := range []string{"sort=other", "lifecycle=other", "page=abc", "page=-1"} {
		q, err := readScheduleListQuery(httptest.NewRequest("GET", "/?"+raw, nil))
		if err != nil || q != (scheduleListQuery{Lifecycle: lifecycleActive, Sort: "asc", Page: 1}) {
			t.Errorf("query %s: got %+v, %v", raw, q, err)
		}
	}
}
