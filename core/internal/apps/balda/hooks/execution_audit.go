package hooks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

func matchesScope(d hookcmd.EffectiveDefinition, provider, value string) (bool, error) {
	if len(d.Providers) > 0 && !slices.Contains(d.Providers, provider) {
		return false, nil
	}
	if d.AdditionalMatcher == "" {
		return true, nil
	}
	re, err := regexp.Compile(d.AdditionalMatcher)
	if err != nil {
		return false, hookcmd.ErrUnavailable
	}
	return re.MatchString(value), nil
}

func (r *Runner) auditedExecute(ctx context.Context, d hookcmd.EffectiveDefinition, e hookcmd.Event) (hookcmd.Result, error) {
	audit, ok := r.snapshots.(hookcmd.ExecutionAudit)
	if !ok {
		if d.PluginID != "" {
			return hookcmd.Result{}, hookcmd.ErrUnavailable
		}
		return r.execute(ctx, d.Definition, e)
	}
	source := "lifecycle"
	if e.Name.ToolEvent() {
		source = "native"
		if e.Source == "adk" {
			source = "adk"
		}
	}
	raw, _ := json.Marshal([3]string{e.SessionID, e.InvocationID, e.ToolCallID})
	digest := sha256.Sum256(raw)
	var id [18]byte
	if _, err := rand.Read(id[:]); err != nil {
		return hookcmd.Result{}, hookcmd.ErrUnavailable
	}
	attempt := hookcmd.Attempt{
		ID: hex.EncodeToString(id[:]), EffectiveID: d.ID, PluginID: d.PluginID,
		Revision: d.PluginRevision, Name: d.Definition.Name, Digest: d.DescriptorDigest,
		Version: d.ApprovalVersion, Event: e.Name, Source: source, Correlation: hex.EncodeToString(digest[:]),
	}
	if audit.BeginHookExecution(ctx, attempt) != nil {
		return hookcmd.Result{}, hookcmd.ErrUnavailable
	}
	start := time.Now()
	result, err := r.execute(ctx, d.Definition, e)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if audit.FinishHookExecution(finish, attempt.ID, auditOutcome(result, err), durationBucket(time.Since(start))) != nil {
		return hookcmd.Result{}, hookcmd.ErrUnavailable
	}
	return result, err
}

func durationBucket(d time.Duration) string {
	switch {
	case d < 100*time.Millisecond:
		return "lt100ms"
	case d < time.Second:
		return "lt1s"
	case d < 10*time.Second:
		return "lt10s"
	default:
		return "gte10s"
	}
}

func auditOutcome(r hookcmd.Result, err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case err != nil:
		return "failed"
	case r.Decision == hookcmd.DecisionDeny:
		return "deny"
	case len(r.UpdatedInput) > 0:
		return "rewrite"
	case len(r.UpdatedOutput) > 0:
		return "replace"
	default:
		return "allow"
	}
}
