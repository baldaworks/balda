//go:build unit || (!integration && !e2e)

package integrations

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/stretchr/testify/require"
)

func TestTelegramInputDefaultsAndHTTPS(t *testing.T) {
	for _, tc := range []struct{ gateway, mode string }{
		{"https://core.example/base/gateway", "webhook"},
		{"http://localhost:8000/gateway", "polling"},
		{"/gateway", "polling"},
	} {
		s := &Service{gateway: tc.gateway}
		r := integrationcmd.Record{ChannelType: "telegram"}
		in := integrationcmd.Input{Secrets: map[string]string{"token": "example"}}
		settings, keys, err := s.normalize(t.Context(), r, in)
		require.NoError(t, err)
		require.Equal(t, tc.mode, settings.Mode)
		require.True(t, *settings.Direct && *settings.Groups)
		if tc.mode == "polling" {
			require.Empty(t, keys["auth_token"])
			in.Options.Mode = "webhook"
			_, _, err = s.normalize(t.Context(), r, in)
			require.ErrorIs(t, err, integrationcmd.FieldError{Field: "mode", Code: "https_required"})
		} else {
			require.NotEmpty(t, keys["auth_token"])
			in.Secrets["auth_token"] = "invalid token"
			_, _, err = s.normalize(t.Context(), r, in)
			require.ErrorIs(t, err, integrationcmd.FieldError{Field: "auth_token", Code: "invalid"})
		}
	}
}
