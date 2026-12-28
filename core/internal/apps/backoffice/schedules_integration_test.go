//go:build integration

package backoffice

import (
	"context"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/google/uuid"
)

type schedulesHTTPFixture struct {
	items       []schedulecmd.Item
	updateErr   error
	creates     []schedulecmd.Create
	updates     []schedulecmd.Update
	selections  []schedulecmd.ChangeSelection
	deletes     []schedulecmd.Delete
	runRequests []schedulecmd.RunNow
	runs        map[string][]schedulecmd.RunItem
	runErr      error
}

func (f *schedulesHTTPFixture) InventoryByFilter(_ context.Context, _ schedulecmd.Authority, filter schedulecmd.InventoryFilter) ([]schedulecmd.Item, error) {
	items := make([]schedulecmd.Item, 0, len(f.items))
	for _, item := range f.items {
		if filter == schedulecmd.InventoryActive && item.Deleted || filter == schedulecmd.InventoryDeleted && !item.Deleted {
			continue
		}
		items = append(items, item)
	}
	return items, nil
}

func (f *schedulesHTTPFixture) Get(_ context.Context, id string, _ schedulecmd.Authority) (schedulecmd.Item, error) {
	for _, item := range f.items {
		if item.Definition.ID == id {
			return item, nil
		}
	}
	return schedulecmd.Item{}, schedulecmd.ErrNotFound
}

func (f *schedulesHTTPFixture) Create(_ context.Context, request schedulecmd.Create) (schedulecmd.Item, error) {
	f.creates = append(f.creates, request)
	return schedulecmd.Item{Definition: request.Definition, Source: "managed", Version: 1, Enabled: true}, nil
}

func (f *schedulesHTTPFixture) Update(_ context.Context, request schedulecmd.Update) (schedulecmd.Item, error) {
	f.updates = append(f.updates, request)
	if f.updateErr != nil {
		return schedulecmd.Item{}, f.updateErr
	}
	return schedulecmd.Item{Definition: request.Definition, Source: "managed", Version: request.ExpectedVersion + 1}, nil
}

func (f *schedulesHTTPFixture) SetEnabled(_ context.Context, request schedulecmd.ChangeSelection) (schedulecmd.Item, error) {
	f.selections = append(f.selections, request)
	return schedulecmd.Item{Definition: schedulecmd.Definition{ID: request.ID}, Source: "managed", Version: request.ExpectedVersion + 1}, nil
}

func (f *schedulesHTTPFixture) Delete(_ context.Context, request schedulecmd.Delete) (schedulecmd.Item, error) {
	f.deletes = append(f.deletes, request)
	return schedulecmd.Item{Definition: schedulecmd.Definition{ID: request.ID}, Source: "managed", Deleted: true}, nil
}

func (f *schedulesHTTPFixture) RunNow(_ context.Context, request schedulecmd.RunNow) (schedulecmd.RunItem, error) {
	f.runRequests = append(f.runRequests, request)
	if f.runErr != nil {
		return schedulecmd.RunItem{}, f.runErr
	}
	if request.ID == "disabled" && !request.ConfirmDisabled {
		return schedulecmd.RunItem{}, schedulecmd.ErrConflict
	}
	if request.ID == "archived" {
		return schedulecmd.RunItem{}, schedulecmd.ErrNotFound
	}
	if _, err := uuid.Parse(request.RequestKey); err != nil {
		return schedulecmd.RunItem{}, schedulecmd.ErrInvalid
	}
	return schedulecmd.RunItem{ID: request.RequestKey, Trigger: "manual", State: "queued"}, nil
}

func (f *schedulesHTTPFixture) History(_ context.Context, id string, beforeAt time.Time, beforeID string, limit int, _ schedulecmd.Authority) ([]schedulecmd.RunItem, error) {
	var page []schedulecmd.RunItem
	for _, run := range f.runs[id] {
		if !beforeAt.IsZero() && (run.RequestedAt.After(beforeAt) || run.RequestedAt.Equal(beforeAt) && run.ID >= beforeID) {
			continue
		}
		page = append(page, run)
		if len(page) == limit {
			break
		}
	}
	return page, nil
}

func (f *schedulesHTTPFixture) RunDetail(_ context.Context, scheduleID, runID string,
	_ schedulecmd.Authority) (schedulecmd.RunDetail, error) {
	for _, run := range f.runs[scheduleID] {
		if run.ID == runID {
			return schedulecmd.RunDetail{Run: run, Input: "private <script>input</script>",
				Output: "sent <script>output</script>"}, nil
		}
	}
	return schedulecmd.RunDetail{}, schedulecmd.ErrNotFound
}
