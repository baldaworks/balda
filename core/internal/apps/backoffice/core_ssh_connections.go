package backoffice

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/users"
)

// SSHConnectionsOperations exposes administration only. Backoffice cannot
// acquire a signer, run an agent or read a protected record through this port.
type SSHConnectionsOperations interface {
	List(ctx context.Context) ([]sshconnections.Connection, error)
	Get(ctx context.Context, id string) (sshconnections.Connection, error)
	Usage(ctx context.Context, ids []string) (map[string]sshconnections.Usage, error)
	Create(ctx context.Context, input sshconnections.CreateInput, audit usercmd.AuditEvent) (sshconnections.Connection, error)
	Update(ctx context.Context, id string, expectedVersion int64, input sshconnections.UpdateInput, audit usercmd.AuditEvent) (sshconnections.Connection, error)
	Delete(ctx context.Context, id string, expectedVersion int64, audit usercmd.AuditEvent) error
	Check(ctx context.Context, id string, expectedVersion int64) error
}

// ConfigureSSHConnections installs the administrative port before startup.
func (r *Runtime) ConfigureSSHConnections(operations SSHConnectionsOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("SSH connection operations must be configured before Backoffice start")
	}
	r.sshConnections = operations
	return nil
}

// Limit explicit logins across all handlers of this Core runtime. Fixed storage
// avoids retaining actor or endpoint identifiers. No lock spans network I/O.
type sshCheckLimit struct {
	mu     sync.Mutex
	recent [6]time.Time
	next   int
}

func (l *sshCheckLimit) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.recent[l.next]) < time.Minute {
		return false
	}
	l.recent[l.next] = now
	l.next = (l.next + 1) % len(l.recent)
	return true
}

type sshAPIProblem struct {
	status  int
	problem coreapi.SSHConnectionProblem
}

func (p *sshAPIProblem) Error() string { return string(p.problem.Code) }

func sshProblem(status int, code coreapi.SSHConnectionProblemCode, field string) *sshAPIProblem {
	problem := coreapi.SSHConnectionProblem{Code: code}
	if field != "" {
		problem.Field.SetTo(field)
	}
	return &sshAPIProblem{status: status, problem: problem}
}

func coreSSHError(err error) error {
	var field sshconnections.FieldError
	var used *sshconnections.InUseError
	switch {
	case errors.As(err, &field):
		return sshProblem(http.StatusUnprocessableEntity, coreapi.SSHConnectionProblemCodeInvalid, field.Field)
	case errors.Is(err, sshconnections.ErrInvalid):
		return usercmd.ErrInvalid
	case errors.Is(err, sshconnections.ErrNotFound):
		return usercmd.ErrNotFound
	case errors.As(err, &used):
		problem := sshProblem(http.StatusConflict, coreapi.SSHConnectionProblemCodeInUse, "")
		problem.problem.ProviderIds = append([]string{}, used.ProviderIDs...)
		return problem
	case errors.Is(err, sshconnections.ErrConflict):
		return sshProblem(http.StatusConflict, coreapi.SSHConnectionProblemCodeVersionConflict, "expected_version")
	case errors.Is(err, sshconnections.ErrHostKeyMismatch):
		return sshProblem(http.StatusBadGateway, coreapi.SSHConnectionProblemCodeHostKeyMismatch, "")
	case errors.Is(err, sshconnections.ErrAuthFailed):
		return sshProblem(http.StatusBadGateway, coreapi.SSHConnectionProblemCodeAuthFailed, "")
	case errors.Is(err, context.DeadlineExceeded):
		return sshProblem(http.StatusGatewayTimeout, coreapi.SSHConnectionProblemCodeTimeout, "")
	default:
		return sshProblem(http.StatusServiceUnavailable, coreapi.SSHConnectionProblemCodeUnavailable, "")
	}
}

func (a *coreApplication) sshPrincipal(ctx context.Context) (security.Principal, error) {
	p, ok := ctx.Value(providerPrincipalKey{}).(security.Principal)
	if !ok || !users.BackofficeCapabilities(p.User).ManageProviders {
		return security.Principal{}, security.ErrForbidden
	}
	if a.sshConnections == nil {
		return security.Principal{}, coreSSHError(sshconnections.ErrUnavailable)
	}
	return p, nil
}

func sshVersion(raw string) (int64, error) {
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 1 || strconv.FormatInt(v, 10) != raw {
		return 0, sshProblem(http.StatusUnprocessableEntity, coreapi.SSHConnectionProblemCodeInvalid, "expected_version")
	}
	return v, nil
}

func sshProjection(item sshconnections.Connection, usage sshconnections.Usage) coreapi.SSHConnection {
	return coreapi.SSHConnection{
		ID: item.ID, Name: item.Name, Host: item.Host, Port: item.Port, User: item.User, Fingerprint: item.Fingerprint,
		Version: strconv.FormatInt(item.Version, 10), HasPrivateKey: !item.Deleted, InUse: usage.InUse, ProviderIds: append([]string{}, usage.ProviderIDs...),
	}
}

func (a *coreApplication) ListSSHConnections(ctx context.Context, params coreapi.ListSSHConnectionsParams) (coreapi.ListSSHConnectionsRes, error) {
	if _, err := a.sshPrincipal(ctx); err != nil {
		return nil, err
	}
	items, err := a.sshConnections.List(ctx)
	if err != nil {
		return nil, coreSSHError(err)
	}
	query := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	rows := slices.DeleteFunc(items, func(c sshconnections.Connection) bool {
		return !strings.Contains(strings.ToLower(c.Name+" "+c.Host+" "+c.User), query)
	})
	slices.SortFunc(rows, func(x, y sshconnections.Connection) int {
		if order := strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)); order != 0 {
			return order
		}
		return strings.Compare(x.ID, y.ID)
	})
	if params.Sort.Or(coreapi.ListSSHConnectionsSortAsc) == coreapi.ListSSHConnectionsSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	selected := rows[start : start+min(size, total-start)]
	result := &coreapi.SSHConnectionPage{Items: make([]coreapi.SSHConnection, 0, len(selected)), Total: total}
	ids := make([]string, len(selected))
	for i, row := range selected {
		ids[i] = row.ID
	}
	usage, err := a.sshConnections.Usage(ctx, ids)
	if err != nil {
		return nil, coreSSHError(err)
	}
	for _, row := range selected {
		result.Items = append(result.Items, sshProjection(row, usage[row.ID]))
	}
	return result, nil
}

func (a *coreApplication) GetSSHConnection(ctx context.Context, params coreapi.GetSSHConnectionParams) (coreapi.GetSSHConnectionRes, error) {
	if _, err := a.sshPrincipal(ctx); err != nil {
		return nil, err
	}
	item, err := a.sshConnections.Get(ctx, params.ID)
	if err != nil {
		return nil, coreSSHError(err)
	}
	usage, err := a.sshConnections.Usage(ctx, []string{item.ID})
	if err != nil {
		return nil, coreSSHError(err)
	}
	result := sshProjection(item, usage[item.ID])
	return &result, nil
}

func (a *coreApplication) CreateSSHConnection(ctx context.Context, req *coreapi.SSHConnectionCreate) (coreapi.CreateSSHConnectionRes, error) {
	p, err := a.sshPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	input := sshconnections.CreateInput{Name: req.Name, Host: req.Host, Port: req.Port, User: req.User, Fingerprint: req.Fingerprint, PrivateKey: []byte(req.PrivateKey)}
	req.PrivateKey = ""
	item, err := a.sshConnections.Create(ctx, input, providerAudit(p))
	if err != nil {
		return nil, coreSSHError(err)
	}
	return &coreapi.SSHConnectionWriteResult{ID: item.ID, Version: strconv.FormatInt(item.Version, 10)}, nil
}

func (a *coreApplication) UpdateSSHConnection(ctx context.Context, req *coreapi.SSHConnectionUpdate, params coreapi.UpdateSSHConnectionParams) (coreapi.UpdateSSHConnectionRes, error) {
	p, err := a.sshPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	v, err := sshVersion(req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	input := sshconnections.UpdateInput{Name: req.Name, PrivateKey: []byte(req.PrivateKey.Or(""))}
	req.PrivateKey = coreapi.OptString{}
	item, err := a.sshConnections.Update(ctx, params.ID, v, input, providerAudit(p))
	if err != nil {
		return nil, coreSSHError(err)
	}
	return &coreapi.SSHConnectionWriteResult{ID: item.ID, Version: strconv.FormatInt(item.Version, 10)}, nil
}

func (a *coreApplication) DeleteSSHConnection(ctx context.Context, req *coreapi.SSHConnectionDelete, params coreapi.DeleteSSHConnectionParams) (coreapi.DeleteSSHConnectionRes, error) {
	p, err := a.sshPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	v, err := sshVersion(req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if !req.Confirm {
		return nil, sshProblem(http.StatusUnprocessableEntity, coreapi.SSHConnectionProblemCodeInvalid, "confirm")
	}
	if err := a.sshConnections.Delete(ctx, params.ID, v, providerAudit(p)); err != nil {
		return nil, coreSSHError(err)
	}
	return &coreapi.DeleteSSHConnectionNoContent{}, nil
}

func (a *coreApplication) CheckSSHConnection(ctx context.Context, req *coreapi.SSHConnectionCheck, params coreapi.CheckSSHConnectionParams) (coreapi.CheckSSHConnectionRes, error) {
	if _, err := a.sshPrincipal(ctx); err != nil {
		return nil, err
	}
	v, err := sshVersion(req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if !a.sshChecks.allow(time.Now()) {
		return nil, sshProblem(http.StatusTooManyRequests, coreapi.SSHConnectionProblemCodeRateLimited, "")
	}
	if err := a.sshConnections.Check(ctx, params.ID, v); err != nil {
		return nil, coreSSHError(err)
	}
	return &coreapi.CheckSSHConnectionNoContent{}, nil
}
