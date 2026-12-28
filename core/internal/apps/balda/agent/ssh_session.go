package agent

import (
	"context"
	"iter"
	"maps"

	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
)

// ADK derives a new invocation for each agent. Preserve the remote view when
// it changes the active agent or tracing context.
type sshInvocation struct {
	adkagent.InvocationContext
	cwd   string
	owner string
}

func (c sshInvocation) Session() session.Session {
	return sshSession{Session: c.InvocationContext.Session(), cwd: c.cwd, owner: c.owner}
}

func (c sshInvocation) WithContext(ctx context.Context) adkagent.InvocationContext {
	c.InvocationContext = c.InvocationContext.WithContext(ctx)
	return c
}

func (c sshInvocation) WithICDelta(delta *adkagent.InvocationContextDelta) adkagent.InvocationContext {
	c.InvocationContext = c.InvocationContext.WithICDelta(delta)
	return c
}

type sshSession struct {
	session.Session
	cwd   string
	owner string
}

func (s sshSession) State() session.State {
	return sshState{State: s.Session.State(), cwd: s.cwd, owner: s.owner}
}

// The local workspace belongs to Balda. ACP can update its own session state
// normally, but only ever sees the remote directory for this instance.
type sshState struct {
	session.State
	cwd   string
	owner string
}

func (s sshState) Get(key string) (any, error) {
	if key == acpagent.CWDStateKey {
		return s.cwd, nil
	}
	value, err := s.State.Get(key)
	return s.view(key, value), err
}

// ACP v3 parks session IDs by owner but shares metadata by default. An
// incoming SSH owner may use its own parked session without inheriting the
// previous provider's system instructions, pending prompt or arbitrary meta.
func (s sshState) view(key string, value any) any {
	if key != acpagent.SessionStateKey {
		return value
	}
	state, ok := value.(map[string]any)
	if !ok {
		return value
	}
	owner, _ := state["owner"].(string)
	if owner != "" && owner == s.owner {
		return value
	}
	visible := maps.Clone(state)
	delete(visible, "meta")
	delete(visible, "pending_prompt_instructions")
	if owner == "" {
		delete(visible, "config_values")
		delete(visible, "control")
	}
	return visible
}

func (s sshState) Set(key string, value any) error {
	if key == acpagent.CWDStateKey {
		return nil
	}
	return s.State.Set(key, value)
}

func (s sshState) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		if !yield(acpagent.CWDStateKey, s.cwd) {
			return
		}
		for key, value := range s.State.All() {
			if key != acpagent.CWDStateKey && !yield(key, s.view(key, value)) {
				return
			}
		}
	}
}
