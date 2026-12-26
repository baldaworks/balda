package state

import (
	"context"
	"database/sql"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

type poolObservation struct {
	previous sql.DBStats
	busy     time.Time
	last     time.Time
}

func (o *poolObservation) sample(now time.Time, stats sql.DBStats) (time.Duration, bool) {
	delta := stats.WaitDuration - o.previous.WaitDuration
	o.previous = stats
	if stats.InUse == 0 || stats.InUse < stats.MaxOpenConnections {
		o.busy = time.Time{}
	} else if o.busy.IsZero() {
		o.busy = now
	}
	if now.Sub(o.last) < 30*time.Second {
		return delta, false
	}
	if delta < time.Second && (o.busy.IsZero() || now.Sub(o.busy) < 3*time.Second) {
		return delta, false
	}
	o.last = now
	return delta, true
}

// monitorSQLitePool reads driver counters without competing for the only
// connection. Consecutive busy samples can represent different transactions.
func monitorSQLitePool(db *sql.DB) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var o poolObservation
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				stats := db.Stats()
				wait, warn := o.sample(now, stats)
				if !warn {
					continue
				}
				event := log.Warn().Int("in_use", stats.InUse).Int64("wait_count_total", stats.WaitCount).
					Dur("wait_duration_total", stats.WaitDuration).Dur("wait_duration_delta", wait)
				if !o.busy.IsZero() {
					event.Dur("busy_samples_span", now.Sub(o.busy))
				}
				if runtime.GOOS == "linux" {
					if data, err := os.ReadFile("/proc/pressure/io"); err == nil {
						for _, line := range strings.Split(string(data), "\n") {
							fields := strings.Fields(line)
							if len(fields) < 2 || (fields[0] != "some" && fields[0] != "full") {
								continue
							}
							if pct, err := strconv.ParseFloat(strings.TrimPrefix(fields[1], "avg10="), 64); err == nil && pct >= 0 && pct <= 100 {
								event.Float64("host_io_"+fields[0]+"_avg10", pct)
							}
						}
					}
				}
				event.Msg("sqlite pool pressure")
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
