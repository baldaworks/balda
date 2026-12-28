package backoffice

import (
	"context"
	"errors"
	"net/http"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/userpassword"
)

type setupAPI struct {
	coreapi.UnimplementedHandler
	store InstallationStore
}

// SetupHandler mounts only the two setup operations before normal startup.
func SetupHandler(store InstallationStore) (http.Handler, error) {
	api := &setupAPI{store: store}
	server, err := coreapi.NewServer(api, api, coreapi.WithErrorHandler(coreError))
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		status := r.Method == http.MethodGet && r.URL.Path == "/setup/status"
		claim := r.Method == http.MethodPost && r.URL.Path == "/setup/claim"
		if !status && !claim {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		server.ServeHTTP(w, r)
	}), nil
}

func (*setupAPI) HandleBearer(context.Context, coreapi.OperationName, coreapi.Bearer) (context.Context, error) {
	return nil, security.ErrForbidden
}

func (*setupAPI) GetSetupStatus(context.Context) (coreapi.GetSetupStatusRes, error) {
	return &coreapi.SetupStatus{State: coreapi.SetupStatusStatePending}, nil
}

func (a *setupAPI) ClaimSetup(ctx context.Context, req *coreapi.SetupClaim) (coreapi.ClaimSetupRes, error) {
	err := ClaimInstallation(ctx, a.store, []byte(req.Code), []byte(req.Password))
	switch {
	case err == nil:
		return &coreapi.ClaimSetupCreated{}, nil
	case errors.Is(err, usercmd.ErrForbidden):
		return &coreapi.ClaimSetupForbidden{}, nil
	case errors.Is(err, usercmd.ErrConflict):
		return &coreapi.ClaimSetupConflict{}, nil
	case errors.Is(err, usercmd.ErrSetupRateLimited):
		return &coreapi.ClaimSetupTooManyRequests{}, nil
	case errors.Is(err, userpassword.ErrInvalidPassword):
		return &coreapi.ClaimSetupUnprocessableEntity{}, nil
	default:
		return &coreapi.ClaimSetupServiceUnavailable{}, nil
	}
}
