//go:build unit || (!integration && !e2e)

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestParseAndSummarize(t *testing.T) {
	input := strings.Join([]string{
		`{"Time":"2026-10-22T00:00:00Z","Action":"start","Package":"example/slow"}`,
		`{"Time":"2026-10-22T00:00:01Z","Action":"output","Package":"example/slow","Test":"TestSlow","Output":"=== RUN   TestSlow\n"}`,
		`{"Time":"2026-10-22T00:00:03Z","Action":"pass","Package":"example/slow","Test":"TestSlow","Elapsed":2}`,
		`{"Time":"2026-10-22T00:00:04Z","Action":"pass","Package":"example/slow","Elapsed":4}`,
		`{"Time":"2026-10-22T00:00:04Z","Action":"pass","Package":"example/fast","Elapsed":1}`,
	}, "\n")
	var log bytes.Buffer

	report, err := parse(strings.NewReader(input), &log)
	if err != nil {
		t.Fatalf("parse() error: %v", err)
	}
	if got, want := log.String(), "=== RUN   TestSlow\n"; got != want {
		t.Errorf("plain log = %q, want %q", got, want)
	}
	summary := report.markdown("Example")
	for _, want := range []string{"Observed wall time: 4s", "`example/slow` | 4.000s", "`example/slow/TestSlow` | 2.000s"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary missing %q:\n%s", want, summary)
		}
	}
}

func TestParseRejectsInvalidStreams(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty"},
		{name: "truncated JSON", input: `{"Action":"pass"`},
		{name: "no package completion", input: `{"Action":"run","Package":"example/pkg","Test":"TestOnly"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parse(strings.NewReader(test.input), &bytes.Buffer{}); err == nil {
				t.Fatal("parse() succeeded, want error")
			}
		})
	}
}

func TestSortedUsesDurationThenName(t *testing.T) {
	got := sorted(map[string]float64{"b": 1, "a": 1, "slow": 3})
	want := []string{"slow", "a", "b"}
	for i, item := range got {
		if item.name != want[i] {
			t.Errorf("item %d = %q, want %q", i, item.name, want[i])
		}
	}
}

func TestLaunchTimeline(t *testing.T) {
	input := strings.Join([]string{
		`{"Time":"2026-10-22T00:00:05Z","Action":"start","Package":"slow"}`,
		`{"Time":"2026-10-22T00:00:06Z","Action":"run","Package":"slow","Test":"TestA"}`,
		`{"Time":"2026-10-22T00:00:04Z","Action":"start","Package":"fast"}`,
		`{"Time":"2026-10-22T00:00:05Z","Action":"run","Package":"fast","Test":"TestB"}`,
		`{"Time":"2026-10-22T00:00:06Z","Action":"pass","Package":"fast","Test":"TestB","Elapsed":1}`,
		`{"Time":"2026-10-22T00:00:07Z","Action":"pass","Package":"fast","Elapsed":3}`,
		`{"Time":"2026-10-22T00:00:07Z","Action":"output","Package":"slow","Test":"TestA","Output":"file.go:1: BALDA_FIXTURE_READY 950ms\n"}`,
		`{"Time":"2026-10-22T00:00:07Z","Action":"run","Package":"slow","Test":"TestA/sub"}`,
		`{"Time":"2026-10-22T00:00:08Z","Action":"pass","Package":"slow","Test":"TestA/sub","Elapsed":1}`,
		`{"Time":"2026-10-22T00:00:09Z","Action":"pass","Package":"slow","Test":"TestA","Elapsed":3}`,
		`{"Time":"2026-10-22T00:00:10Z","Action":"pass","Package":"slow","Elapsed":5}`,
	}, "\n")
	got, err := parse(strings.NewReader(input), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	entry := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	got.timing = timing{
		entry:      entry,
		buildStart: entry.Add(time.Second),
		buildEnd:   entry.Add(2 * time.Second),
		started:    entry.Add(3 * time.Second),
		finished:   entry.Add(11 * time.Second),
	}
	summary := got.markdown("Parallel")
	for _, want := range []string{
		"Summary build: 1s", "Go command to first package: 1s", "Go command to first test: 2s",
		"Task to first test: 5s", "Go command to result: 8s", "Task to result: 11s", "`slow/TestA` | 0.950s",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("missing %q in %s", want, summary)
		}
	}
	if got.runs != 3 || !strings.Contains(got.timeline.String(), "run\tslow\tTestA/sub\t") {
		t.Errorf("incomplete timeline: %s", got.timeline.String())
	}
}

func TestExcludeInvalidComparisons(t *testing.T) {
	const start = `{"Action":"start","Package":"p"}` + "\n"
	const run = `{"Action":"run","Package":"p","Test":"TestA"}` + "\n"
	const pass = `{"Action":"pass","Package":"p"}`
	cases := []struct {
		name, stream, want string
		incomplete         bool
	}{
		{"empty selection", start + pass, "No selected tests ran", false},
		{"skipped", start + run + `{"Action":"skip","Package":"p","Test":"TestA"}` + "\n" + pass, "skipped tests: 1", false},
		{"cached", start + run + `{"Action":"pass","Package":"p","Test":"TestA"}
{"Action":"output","Package":"p","Output":"ok  p (cached)\n"}
` + pass, "cached packages: 1", false},
		{"cached with coverage", start + run + `{"Action":"pass","Package":"p","Test":"TestA"}
{"Action":"output","Package":"p","Output":"ok \tp\t(cached)\tcoverage: 61.3% of statements\n"}
` + pass, "cached packages: 1", false},
		{"failed", start + run + `{"Action":"fail","Package":"p","Test":"TestA"}
{"Action":"fail","Package":"p"}`, "fail events: 2", false},
		{"unterminated test", start + run + pass, "Incomplete event stream", true},
		{"partial JSON", start + pass + "\n" + `{"Action":`, "Incomplete event stream", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parse(strings.NewReader(tc.stream), io.Discard)
			if (err != nil) != tc.incomplete {
				t.Fatalf("parse error = %v", err)
			}
			got.incomplete = err != nil
			summary := got.markdown("Timing")
			if !strings.Contains(summary, tc.want) || !strings.Contains(summary, "Exclude this run") {
				t.Errorf("invalid measurement was not marked: %s", summary)
			}
		})
	}
}
