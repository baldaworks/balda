//go:build integration

package slackagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReadThreadBeforePaginatesWithExclusiveCutoffAndProvenance(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var cursors []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/conversations.replies" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer xoxb-test" {
			t.Errorf("Authorization = %q", got)
		}
		query := r.URL.Query()
		if query.Get("channel") != "C123" || query.Get("ts") != "100.1" || query.Get("latest") != "100.4" || query.Get("inclusive") != "false" || query.Get("limit") != "200" {
			t.Errorf("query = %v", query)
		}
		mu.Lock()
		cursors = append(cursors, query.Get("cursor"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if query.Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"ok":true,"has_more":true,"response_metadata":{"next_cursor":"next"},"messages":[{"ts":"100.1","user":"U1","text":"root","files":[{"id":"F-ROOT","name":"root.png","mimetype":"image/png","size":7,"url_private":"https://files.slack.com/root-secret"}]},{"ts":"100.3","bot_id":"B1","text":"bot context","files":[{"id":"F-FIRST","name":"first.txt"},{"id":"F-SECOND","name":"second.txt"}]},{"ts":"100.4","user":"U2","text":"trigger must be excluded","files":[{"id":"F-TRIGGER"}]},{"ts":"100.5","user":"U3","text":"later must be excluded","files":[{"id":"F-LATER"}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"messages":[{"ts":"100.2","files":[{"id":"F-ONLY","title":"file only","url_private_download":"https://files.slack.com/file-only-secret"}]},{"ts":"100.3","text":"duplicate timestamp","files":[{"id":"F-DUPLICATE"}]},{"ts":"99.9","text":""}]}`))
	}))
	t.Cleanup(server.Close)

	snapshot, err := NewClientWithBaseURL(server.URL, "xoxb-test").ReadThreadBefore(context.Background(), "C123", "100.1", "100.4")
	if err != nil {
		t.Fatalf("ReadThreadBefore() error = %v", err)
	}
	if !snapshot.Available || snapshot.Truncated || len(snapshot.Messages) != 3 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Messages[0].Text != "root" || snapshot.Messages[0].AuthorType != ThreadAuthorHuman || snapshot.Messages[1].Text != "" || snapshot.Messages[1].AuthorType != ThreadAuthorUnknown || snapshot.Messages[2].AuthorType != ThreadAuthorBot {
		t.Fatalf("messages = %+v", snapshot.Messages)
	}
	if got := fileIDs(snapshot.Messages[0].files); strings.Join(got, ",") != "F-ROOT" {
		t.Fatalf("root file IDs = %v", got)
	}
	if got := fileIDs(snapshot.Messages[1].files); strings.Join(got, ",") != "F-ONLY" {
		t.Fatalf("file-only message IDs = %v", got)
	}
	if got := fileIDs(snapshot.Messages[2].files); strings.Join(got, ",") != "F-FIRST,F-SECOND" {
		t.Fatalf("bot file IDs = %v", got)
	}
	encoded, err := json.Marshal(snapshot.Messages)
	if err != nil {
		t.Fatalf("json.Marshal(messages) error = %v", err)
	}
	for _, forbidden := range []string{"root-secret", "file-only-secret", "F-ROOT", "F-ONLY", "F-FIRST", "F-SECOND"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("encoded messages leaked private file state %q: %s", forbidden, encoded)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(cursors) != 2 || cursors[0] != "" || cursors[1] != "next" {
		t.Fatalf("cursors = %#v", cursors)
	}
}

func fileIDs(files []FileRef) []string {
	ids := make([]string, 0, len(files))
	for _, file := range files {
		ids = append(ids, file.ID)
	}
	return ids
}

func TestReadThreadBeforeClassifiesFailuresWithoutResponseContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		status        int
		body          string
		retryAfter    string
		wantCode      string
		wantRetryable bool
	}{
		{name: "rate limited", status: http.StatusTooManyRequests, body: `private thread content`, retryAfter: "9", wantRetryable: true},
		{name: "missing scope", status: http.StatusOK, body: `{"ok":false,"error":"missing_scope"}`, wantCode: "missing_scope"},
		{name: "malformed", status: http.StatusOK, body: `{"private":"secret discussion"`, wantCode: "malformed_response", wantRetryable: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if test.retryAfter != "" {
					w.Header().Set("Retry-After", test.retryAfter)
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			t.Cleanup(server.Close)
			_, err := NewClientWithBaseURL(server.URL, "xoxb-test").ReadThreadBefore(context.Background(), "C123", "100.1", "100.2")
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %T %v", err, err)
			}
			if apiErr.Code != test.wantCode || IsRetryableSlackError(err) != test.wantRetryable {
				t.Fatalf("APIError = %+v", apiErr)
			}
			if test.retryAfter != "" && apiErr.RetryAfter != 9*time.Second {
				t.Fatalf("RetryAfter = %v", apiErr.RetryAfter)
			}
			if strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "secret discussion") {
				t.Fatalf("error leaked response content: %v", err)
			}
		})
	}
}

func TestReadThreadBeforeStopsAtPageBudgetAndMarksTruncation(t *testing.T) {
	t.Parallel()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		next := "page-" + strconv.Itoa(calls+1)
		_, _ = w.Write([]byte(`{"ok":true,"has_more":true,"response_metadata":{"next_cursor":"` + next + `"},"messages":[{"ts":"100.` + leftPad(calls, 6) + `","user":"U1","text":"context"}]}`))
	}))
	t.Cleanup(server.Close)
	snapshot, err := NewClientWithBaseURL(server.URL, "xoxb-test").ReadThreadBefore(context.Background(), "C123", "100.0", "101.0")
	if err != nil {
		t.Fatalf("ReadThreadBefore() error = %v", err)
	}
	if calls != threadHistoryMaxPages || !snapshot.Truncated {
		t.Fatalf("calls/truncated = %d/%v", calls, snapshot.Truncated)
	}
}

func TestReadThreadBeforeHonorsCancellation(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-time.After(time.Second)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := NewClientWithBaseURL(server.URL, "xoxb-test").ReadThreadBefore(ctx, "C123", "100.1", "100.2")
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context canceled", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("ReadThreadBefore did not honor cancellation")
	}
}
