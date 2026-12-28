package balda

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

// ServeSetup runs only until the first administrator has been created.
func ServeSetup(ctx context.Context, addr, base string, store *state.Installation) (result error) {
	api, err := backoffice.SetupHandler(store)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	prefix := base + "/api/core/v1"
	mux.Handle(prefix+"/setup/", http.StripPrefix(prefix, api))
	mux.HandleFunc("GET "+base+"/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	server := httpfx.NewServer(addr, mux)
	if err := server.Start(); err != nil {
		return err
	}
	// Observe commits from either the web wizard or the local bootstrap CLI.
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	defer func() { result = errors.Join(result, server.Stop(context.Background())) }()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-server.Done():
			return errors.Join(errors.New("setup listener stopped"), server.Err())
		case <-ticker.C:
			pending, err := store.Pending(ctx)
			if err != nil || !pending {
				return err
			}
		}
	}
}
