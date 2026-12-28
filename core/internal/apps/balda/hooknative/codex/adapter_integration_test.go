//go:build integration

package codex_test

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hooknative/codex"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknativeadaptertest"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknativetest"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

func TestAdapterContract(t *testing.T) {
	hooknativetest.RunAdapterContract(t, hooknativeadaptertest.RealAdapterFactory(codex.New, codex.Protocol{}, agentconfig.AgentTypeCodexACP, false))
}
