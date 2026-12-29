package mcpfx

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

type diagnosticValues struct {
	values mcpcmd.LaunchValues
	err    error
}

func (v diagnosticValues) ResolveValues(mcpcmd.Revision) (mcpcmd.LaunchValues, error) {
	return v.values, v.err
}

type diagnosticTokens struct {
	token string
	err   error
}

func (t diagnosticTokens) DiagnosticAccessToken(context.Context, mcpcmd.AuthBinding, []string) (string, error) {
	return t.token, t.err
}
