package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

type event struct {
	Time    time.Time `json:"Time"`
	Action  string    `json:"Action"`
	Package string    `json:"Package"`
	Test    string    `json:"Test"`
	Elapsed float64   `json:"Elapsed"`
	Output  string    `json:"Output"`
}

type duration struct {
	name    string
	seconds float64
}

type timing struct {
	entry, buildStart, buildEnd time.Time
	started, finished           time.Time
	status                      int
}

type report struct {
	timing
	timeline   bytes.Buffer
	fixtures   map[string]float64
	start      time.Time
	firstRun   time.Time
	runs       int
	skips      int
	cached     int
	failures   int
	incomplete bool
	packages   map[string]float64
	tests      map[string]float64
	first      time.Time
	last       time.Time
	events     int
}

func main() {
	var title string
	var outputPath string
	var logPath, timelinePath string
	var clock timing
	flag.TextVar(&clock.entry, "entry", time.Time{}, "outer task start (RFC3339)")
	flag.TextVar(&clock.buildStart, "build-start", time.Time{}, "summary build start (RFC3339)")
	flag.TextVar(&clock.buildEnd, "build-end", time.Time{}, "summary build end (RFC3339)")
	flag.TextVar(&clock.started, "started", time.Time{}, "go test start (RFC3339)")
	flag.TextVar(&clock.finished, "finished", time.Time{}, "go test exit (RFC3339)")
	flag.IntVar(&clock.status, "status", 0, "go test exit code")
	flag.StringVar(&timelinePath, "timeline", "", "optional package and test timeline TSV path")
	flag.StringVar(&title, "title", "Go test", "heading used in the Markdown summary")
	flag.StringVar(&outputPath, "output", "", "Markdown summary output path")
	flag.StringVar(&logPath, "log", "", "plain test output path")
	flag.Parse()

	if outputPath == "" || logPath == "" {
		fmt.Fprintln(os.Stderr, "-output and -log are required")
		os.Exit(2)
	}

	logFile, err := os.Create(logPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create test log: %v\n", err)
		os.Exit(1)
	}
	report, parseErr := parse(os.Stdin, logFile)
	closeErr := logFile.Close()
	report.timing = clock
	report.incomplete = parseErr != nil
	if timelinePath != "" {
		if err := os.WriteFile(timelinePath, report.timeline.Bytes(), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write timeline: %v\n", err)
			os.Exit(1)
		}
	}
	if closeErr != nil {
		fmt.Fprintf(os.Stderr, "close test log: %v\n", closeErr)
		os.Exit(1)
	}

	if err := os.WriteFile(outputPath, []byte(report.markdown(title)), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write timing summary: %v\n", err)
		os.Exit(1)
	}
	if parseErr != nil {
		fmt.Fprintf(os.Stderr, "parse go test JSON: %v\n", parseErr)
		os.Exit(1)
	}
}

func parse(r io.Reader, log io.Writer) (report, error) {
	report := report{
		fixtures: make(map[string]float64),
		packages: make(map[string]float64),
		tests:    make(map[string]float64),
	}
	pending := make(map[string]bool)
	report.timeline.WriteString("time\taction\tpackage\ttest\telapsed_s\n")
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var event event
		if err := json.Unmarshal(line, &event); err != nil {
			return report, fmt.Errorf("event %d: %w", report.events+1, err)
		}
		report.events++
		if event.Output != "" {
			if _, err := io.WriteString(log, event.Output); err != nil {
				return report, fmt.Errorf("write plain log: %w", err)
			}
		}
		if !event.Time.IsZero() {
			if report.first.IsZero() || event.Time.Before(report.first) {
				report.first = event.Time
			}
			if report.last.IsZero() || event.Time.After(report.last) {
				report.last = event.Time
			}
		}
		if event.Package == "" {
			continue
		}
		if event.Action == "output" {
			report.output(event)
			continue
		}
		if event.Action != "start" && event.Action != "run" && !isFinal(event.Action) {
			continue
		}
		fmt.Fprintf(&report.timeline, "%s\t%s\t%s\t%s\t%g\n",
			event.Time.UTC().Format(time.RFC3339Nano), event.Action, event.Package, event.Test, event.Elapsed)
		key := event.Package + "\t" + event.Test
		switch event.Action {
		case "start":
			pending[key] = true
			if report.start.IsZero() || event.Time.Before(report.start) {
				report.start = event.Time
			}
			continue
		case "run":
			pending[key] = true
			report.runs++
			if report.firstRun.IsZero() || event.Time.Before(report.firstRun) {
				report.firstRun = event.Time
			}
			continue
		case "skip":
			if event.Test != "" {
				report.skips++
			}
		case "fail":
			report.failures++
		}
		delete(pending, key)
		if event.Test == "" {
			report.packages[event.Package] = event.Elapsed
			continue
		}
		report.tests[event.Package+"/"+event.Test] = event.Elapsed
	}
	if err := scanner.Err(); err != nil {
		return report, fmt.Errorf("read event stream: %w", err)
	}
	if report.events == 0 {
		return report, errors.New("event stream is empty")
	}
	if len(pending) != 0 {
		return report, fmt.Errorf("event stream ended with %d unfinished entries", len(pending))
	}
	if len(report.packages) == 0 {
		return report, errors.New("event stream has no final package events")
	}
	return report, nil
}

func (r *report) output(e event) {
	if e.Test == "" {
		fields := strings.Fields(e.Output)
		if len(fields) >= 3 && fields[0] == "ok" && fields[1] == e.Package && fields[2] == "(cached)" {
			r.cached++
		}
		return
	}
	if _, value, ok := strings.Cut(e.Output, "BALDA_FIXTURE_READY "); ok {
		if d, err := time.ParseDuration(strings.TrimSpace(value)); err == nil && d >= 0 {
			r.fixtures[e.Package+"/"+e.Test] = d.Seconds()
		}
	}
}

func isFinal(action string) bool {
	return action == "pass" || action == "fail" || action == "skip"
}

func (r report) markdown(title string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s timing\n\n", title)
	fmt.Fprintf(&b, "- Events: %d\n", r.events)
	fmt.Fprintf(&b, "- Packages: %d\n", len(r.packages))
	fmt.Fprintf(&b, "- Observed wall time: %s\n", r.wallTime().Round(time.Millisecond))
	fmt.Fprintf(&b, "- Runs including subtests: %d, skipped tests: %d, cached packages: %d, fail events: %d, exit: %d\n",
		r.runs, r.skips, r.cached, r.failures, r.status)
	if r.incomplete {
		b.WriteString("- Incomplete event stream.\n")
	}
	if r.runs == 0 {
		b.WriteString("- No selected tests ran.\n")
	}
	if r.incomplete || r.runs == 0 || r.cached > 0 || r.failures > 0 || r.status != 0 || r.skips == r.runs {
		b.WriteString("- Exclude this run from comparisons.\n")
	}
	writeInterval(&b, "Summary build", r.buildStart, r.buildEnd)
	writeInterval(&b, "Task to first test", r.entry, r.firstRun)
	writeInterval(&b, "Go command to first package", r.started, r.start)
	writeInterval(&b, "Go command to first test", r.started, r.firstRun)
	writeInterval(&b, "Go command to result", r.started, r.finished)
	writeInterval(&b, "Task to result", r.entry, r.finished)
	b.WriteByte('\n')
	if len(r.fixtures) > 0 {
		writeTable(&b, "Fixture preparation inside tests", sorted(r.fixtures), 20)
	}
	writeTable(&b, "Slowest packages", sorted(r.packages), 20)
	writeTable(&b, "Slowest tests", sorted(r.tests), 20)
	return b.String()
}

func writeInterval(b *strings.Builder, label string, start, end time.Time) {
	if !start.IsZero() && !end.IsZero() && !end.Before(start) {
		fmt.Fprintf(b, "- %s: %s\n", label, end.Sub(start).Round(time.Millisecond))
	}
}

func (r report) wallTime() time.Duration {
	if r.first.IsZero() || r.last.IsZero() || r.last.Before(r.first) {
		return 0
	}
	return r.last.Sub(r.first)
}

func sorted(values map[string]float64) []duration {
	items := make([]duration, 0, len(values))
	for name, seconds := range values {
		items = append(items, duration{name: name, seconds: seconds})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].seconds == items[j].seconds {
			return items[i].name < items[j].name
		}
		return items[i].seconds > items[j].seconds
	})
	return items
}

func writeTable(b *strings.Builder, heading string, items []duration, limit int) {
	fmt.Fprintf(b, "### %s\n\n", heading)
	if len(items) == 0 {
		b.WriteString("No completed entries.\n\n")
		return
	}
	b.WriteString("| Name | Duration |\n| --- | ---: |\n")
	if len(items) > limit {
		items = items[:limit]
	}
	for _, item := range items {
		name := strings.ReplaceAll(item.name, "|", "\\|")
		fmt.Fprintf(b, "| `%s` | %.3fs |\n", name, item.seconds)
	}
	b.WriteString("\n")
}
