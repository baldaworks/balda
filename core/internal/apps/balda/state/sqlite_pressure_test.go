//go:build unit || (!integration && !e2e)

package state

import (
	"database/sql"
	"testing"
	"time"
)

func TestSQLitePressureSamples(t *testing.T) {
	var o poolObservation
	now := time.Now()
	stats := sql.DBStats{MaxOpenConnections: 1, InUse: 1}
	for _, step := range []struct {
		second int
		warn   bool
	}{{0, false}, {2, false}, {3, true}, {4, false}, {33, true}} {
		if _, got := o.sample(now.Add(time.Duration(step.second)*time.Second), stats); got != step.warn {
			t.Fatalf("sample %d: warn=%t", step.second, got)
		}
	}
	stats.InUse = 0
	stats.WaitDuration = 2 * time.Second
	if delta, warn := o.sample(now.Add(time.Minute*2), stats); !warn || delta != stats.WaitDuration || !o.busy.IsZero() {
		t.Fatal("missed completed wait")
	}
	if _, warn := o.sample(now.Add(time.Minute*3), stats); warn {
		t.Fatal("reported historical wait twice")
	}
}
