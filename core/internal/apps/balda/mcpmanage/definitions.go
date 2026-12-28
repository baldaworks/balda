package mcpmanage

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// Mutation is the feature's atomic definition, authority and audit write.
type Mutation struct {
	Connection      mcpcmd.Connection
	Revision        *mcpcmd.Revision
	ExpectedVersion uint64
	Recreate        bool
	Authority       mcpcmd.Authority
	Audit           usercmd.AuditEvent
}

// DefinitionStore owns durable definitions; authority is fenced at commit.
type DefinitionStore interface {
	CheckMCPAuthority(ctx context.Context, authority mcpcmd.Authority) error
	SaveDefinition(ctx context.Context, mutation Mutation) error
	GetMCPConnection(ctx context.Context, id string) (mcpcmd.Connection, bool, error)
	ListMCPConnections(ctx context.Context) ([]mcpcmd.Connection, error)
	GetMCPRevision(ctx context.Context, connectionID, revisionID string) (mcpcmd.Revision, bool, error)
	GetMCPGrant(ctx context.Context, binding mcpcmd.AuthBinding) (mcpcmd.Grant, bool, error)
}

// Configured supplies immutable, already-redacted file-owned definitions.
type Configured interface {
	MCPDefinitions(ctx context.Context) ([]mcpcmd.Item, error)
	ProviderIDs(ctx context.Context) ([]string, error)
}

// Catalog serializes commit and whole-catalog publication under its shared
// mutation lock. Health must describe the exact connection version/revision.
type Catalog interface {
	PublishMCP(ctx context.Context, commit func() error) error
	MCPHealth(ctx context.Context, connection mcpcmd.Connection) (mcpcmd.Status, int, error)
	RetryMCPAuthorization(ctx context.Context, binding mcpcmd.AuthBinding) error
}

// Probe checks a candidate without selecting it for provider execution.
type Probe interface {
	ProbeMCP(ctx context.Context, revision mcpcmd.Revision) (int, error)
}

// DiagnosticProbe checks one authoritative exact revision without publishing
// runtime health or accepting candidate definition fields.
type DiagnosticProbe interface {
	DiagnoseMCP(ctx context.Context, revision mcpcmd.Revision) mcpcmd.DiagnosticResult
}

// Definitions owns hybrid definition validation and management.
type Definitions struct {
	credentials        *Service
	store              DefinitionStore
	configured         Configured
	catalog            Catalog
	probe              Probe
	diagnostic         DiagnosticProbe
	diagnosticMu       sync.RWMutex
	diagnosticSequence uint64
	diagnostics        map[string]diagnosticObservation
}

type diagnosticObservation struct {
	sequence   uint64
	revisionID string
	result     mcpcmd.DiagnosticResult
}

// NewDefinitions binds the feature to the shared store and catalog owners.
func NewDefinitions(credentials *Service, store DefinitionStore, configured Configured, catalog Catalog, probe Probe, diagnostic DiagnosticProbe) (*Definitions, error) {
	if credentials == nil || store == nil || configured == nil || catalog == nil || probe == nil || diagnostic == nil {
		return nil, mcpcmd.ErrInvalid
	}
	return &Definitions{
		credentials: credentials,
		store:       store,
		configured:  configured,
		catalog:     catalog,
		probe:       probe,
		diagnostic:  diagnostic,
		diagnostics: make(map[string]diagnosticObservation),
	}, nil
}

// Create validates and persists a new managed connection and revision.
func (s *Definitions) Create(ctx context.Context, request mcpcmd.CreateDefinition) (mcpcmd.Item, error) {
	if !validPublicID(request.PublicID) || request.Definition.AuthBinding != nil || request.Definition.ConfigRevision != "" {
		return mcpcmd.Item{}, mcpcmd.ErrInvalid
	}
	tombstone, err := s.createTarget(ctx, request.PublicID)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	c := mcpcmd.Connection{ID: rand.Text(), PublicID: request.PublicID, Source: mcpcmd.SourceManaged, CurrentRevisionID: rand.Text(), Enabled: request.Enabled, CreatedAt: request.Authority.At, UpdatedAt: request.Authority.At}
	version, recreate := uint64(0), false
	if tombstone != nil {
		c = *tombstone
		version, recreate = c.Version, true
		c.CurrentRevisionID = rand.Text()
		c.Enabled, c.Deleted = request.Enabled, false
		if request.Authority.At.After(c.UpdatedAt) {
			c.UpdatedAt = request.Authority.At
		}
	}
	r, err := s.prepare(ctx, nil, c, request.Definition, request.Values)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	return s.save(ctx, c, &r, version, recreate, request.Authority)
}

func (s *Definitions) createTarget(ctx context.Context, publicID string) (*mcpcmd.Connection, error) {
	configured, err := s.configured.MCPDefinitions(ctx)
	if err != nil {
		return nil, safeOperationError(err)
	}
	for _, item := range configured {
		if item.Connection.PublicID == publicID {
			return nil, mcpcmd.ErrConflict
		}
	}
	connections, err := s.store.ListMCPConnections(ctx)
	if err != nil {
		return nil, safeOperationError(err)
	}
	for i := range connections {
		c := &connections[i]
		if c.PublicID != publicID {
			continue
		}
		if c.Source != mcpcmd.SourceManaged || !c.Deleted {
			return nil, mcpcmd.ErrConflict
		}
		return c, nil
	}
	return nil, nil
}

func (s *Definitions) prepare(ctx context.Context, previous *mcpcmd.Revision, c mcpcmd.Connection, definition mcpcmd.Definition, edits mcpcmd.ValueEdits) (mcpcmd.Revision, error) {
	// Existing bindings are changed only through explicit value edits. Creation
	// may carry public literal/reference bindings, never a pre-encrypted payload.
	r, err := s.credentials.PrepareRevision(previous, mcpcmd.Revision{ConnectionID: c.ID, ID: c.CurrentRevisionID, Definition: definition, CreatedAt: c.UpdatedAt}, edits)
	if err != nil {
		return mcpcmd.Revision{}, err
	}
	providers, err := s.configured.ProviderIDs(ctx)
	if err != nil {
		return mcpcmd.Revision{}, safeOperationError(err)
	}
	if err := s.validateRevision(r, providers); err != nil {
		return mcpcmd.Revision{}, err
	}
	return r, nil
}

func (s *Definitions) checkConflict(ctx context.Context, publicID, except string) error {
	configured, err := s.configured.MCPDefinitions(ctx)
	if err != nil {
		return safeOperationError(err)
	}
	for _, item := range configured {
		if item.Connection.PublicID == publicID {
			return mcpcmd.ErrConflict
		}
	}
	connections, err := s.store.ListMCPConnections(ctx)
	if err != nil {
		return safeOperationError(err)
	}
	for _, c := range connections {
		if c.PublicID == publicID && c.ID != except {
			return mcpcmd.ErrConflict
		}
	}
	return nil
}

func (s *Definitions) save(ctx context.Context, c mcpcmd.Connection, r *mcpcmd.Revision, version uint64, recreate bool, authority mcpcmd.Authority) (mcpcmd.Item, error) {
	if authority.At.IsZero() {
		return mcpcmd.Item{}, mcpcmd.ErrInvalid
	}
	audit := usercmd.AuditEvent{ID: rand.Text(), Action: usercmd.AuditActionMCPDefinitionChanged, Outcome: usercmd.AuditOutcomeSucceeded, ActorUserID: authority.UserID, ActorSessionID: authority.SessionID, TargetType: usercmd.AuditTargetMCP, TargetID: c.ID, Source: "mcpmanage", OccurredAt: authority.At}
	committed := false
	err := s.catalog.PublishMCP(ctx, func() error {
		if committed {
			return mcpcmd.ErrConflict
		}
		// Publication can queue behind external discovery. Fence the current
		// family/assurance at commit time, not at the original request time.
		authority.At = time.Now().UTC()
		// Metadata remains monotonic across a wall-clock rollback. Security
		// authority and audit time still use the current clock for freshness.
		if c.UpdatedAt.Before(c.CreatedAt) {
			c.UpdatedAt = c.CreatedAt
		}
		if authority.At.After(c.UpdatedAt) {
			c.UpdatedAt = authority.At
		}
		audit.OccurredAt = authority.At
		err := s.store.SaveDefinition(ctx, Mutation{Connection: c, Revision: r, ExpectedVersion: version, Recreate: recreate, Authority: authority, Audit: audit})
		committed = err == nil
		return err
	})
	if !committed {
		if err == nil {
			err = mcpcmd.ErrUnavailable
		}
		return mcpcmd.Item{}, safeOperationError(err)
	}
	// A failed publish leaves the version marker pending; the durable save is
	// returned explicitly, allowing catalog recovery rather than duplicate writes.
	saved := mcpcmd.Item{Connection: c, Status: mcpcmd.StatusPending}
	saved.Connection.Version = version + 1
	if r != nil {
		saved.Definition = r.Definition
	}
	c, found, readErr := s.store.GetMCPConnection(ctx, c.ID)
	if readErr != nil {
		return saved, safeOperationError(readErr)
	}
	if !found {
		return saved, mcpcmd.ErrNotFound
	}
	item, itemErr := s.item(ctx, c)
	if itemErr != nil {
		return saved, itemErr
	}
	if err != nil && item.Status == mcpcmd.StatusReady {
		item.Status = mcpcmd.StatusPending
		item.ToolCount = 0
	}
	return item, nil
}

func (s *Definitions) item(ctx context.Context, c mcpcmd.Connection) (mcpcmd.Item, error) {
	r, found, err := s.store.GetMCPRevision(ctx, c.ID, c.CurrentRevisionID)
	if err != nil {
		return mcpcmd.Item{}, safeOperationError(err)
	}
	if !found {
		return mcpcmd.Item{}, mcpcmd.ErrUnavailable
	}
	item := mcpcmd.Item{Connection: c, Definition: r.Definition, Status: mcpcmd.StatusPending}
	switch {
	case c.Deleted:
		item.Status = mcpcmd.StatusDeleted
	case !c.Enabled:
		item.Status = mcpcmd.StatusDisabled
	case c.PublishedVersion != c.Version:
	default:
		status, count, err := s.catalog.MCPHealth(ctx, c)
		if err != nil {
			item.Status = mcpcmd.StatusUnavailable
			break
		}
		if status == mcpcmd.StatusReady && count >= 0 {
			item.Status = status
			item.ToolCount = count
		} else if status == mcpcmd.StatusUnavailable || status == mcpcmd.StatusAuthRequired || status == mcpcmd.StatusDisconnected {
			item.Status = status
		}
	}
	return item, nil
}

func safeOperationError(err error) error {
	if err == nil {
		return nil
	}
	for _, safe := range []error{context.Canceled, context.DeadlineExceeded, mcpcmd.ErrInvalid, mcpcmd.ErrConflict, mcpcmd.ErrNotFound, mcpcmd.ErrForbidden, mcpcmd.ErrCredentials, mcpcmd.ErrUnavailable, mcpcmd.ErrAuthRequired, mcpcmd.ErrDisconnected, mcpcmd.ErrAuthAttempt} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	return mcpcmd.ErrUnavailable
}

// Update creates a new immutable revision while preserving public identity.
func (s *Definitions) Update(ctx context.Context, request mcpcmd.UpdateDefinition) (mcpcmd.Item, error) {
	c, r, err := s.prepareUpdate(ctx, request)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	return s.save(ctx, c, &r, request.ExpectedVersion, false, request.Authority)
}

func (s *Definitions) prepareUpdate(ctx context.Context, request mcpcmd.UpdateDefinition) (mcpcmd.Connection, mcpcmd.Revision, error) {
	c, err := s.managed(ctx, request.ConnectionID, request.ExpectedVersion)
	if err != nil {
		return mcpcmd.Connection{}, mcpcmd.Revision{}, err
	}
	if err := s.checkConflict(ctx, c.PublicID, c.ID); err != nil {
		return mcpcmd.Connection{}, mcpcmd.Revision{}, err
	}
	previous, found, err := s.store.GetMCPRevision(ctx, c.ID, c.CurrentRevisionID)
	if err != nil {
		return mcpcmd.Connection{}, mcpcmd.Revision{}, safeOperationError(err)
	}
	if !found {
		return mcpcmd.Connection{}, mcpcmd.Revision{}, mcpcmd.ErrUnavailable
	}
	definition := request.Definition
	if definition.ConfigRevision != "" {
		return mcpcmd.Connection{}, mcpcmd.Revision{}, mcpcmd.ErrInvalid
	}
	if definition.AuthBinding != nil && (previous.Definition.AuthBinding == nil || *definition.AuthBinding != *previous.Definition.AuthBinding) {
		return mcpcmd.Connection{}, mcpcmd.Revision{}, mcpcmd.ErrInvalid
	}
	// Connection edits do not select or revoke authorization. The explicit
	// authorization operation owns scopes and OAuth intent for remote revisions.
	definition.OAuth, definition.Scopes = false, nil
	if definition.Transport == mcpcmd.TransportHTTP || definition.Transport == mcpcmd.TransportSSE {
		definition.OAuth = previous.Definition.OAuth
		definition.Scopes = slices.Clone(previous.Definition.Scopes)
	}
	definition.AuthBinding = nil
	if definition.OAuth && previous.Definition.OAuth && definition.URL == previous.Definition.URL && definition.Transport == previous.Definition.Transport {
		definition.AuthBinding = previous.Definition.AuthBinding
	}
	c.CurrentRevisionID = rand.Text()
	c.Enabled = request.Enabled
	if request.Authority.At.After(c.UpdatedAt) {
		c.UpdatedAt = request.Authority.At
	}
	r, err := s.prepare(ctx, &previous, c, definition, request.Values)
	if err != nil {
		return mcpcmd.Connection{}, mcpcmd.Revision{}, err
	}
	return c, r, nil
}

// SetEnabled changes new selection without rewriting retained definitions.
func (s *Definitions) SetEnabled(ctx context.Context, request mcpcmd.ChangeSelection) (mcpcmd.Item, error) {
	return s.changeSelection(ctx, request, false)
}

// Delete tombstones an identity; historical revisions and pins remain intact.
func (s *Definitions) Delete(ctx context.Context, request mcpcmd.ChangeSelection) (mcpcmd.Item, error) {
	return s.changeSelection(ctx, request, true)
}

func (s *Definitions) changeSelection(ctx context.Context, request mcpcmd.ChangeSelection, deleted bool) (mcpcmd.Item, error) {
	c, err := s.managed(ctx, request.ConnectionID, request.ExpectedVersion)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	if request.Enabled && !deleted {
		if err := s.checkConflict(ctx, c.PublicID, c.ID); err != nil {
			return mcpcmd.Item{}, err
		}
		r, found, err := s.store.GetMCPRevision(ctx, c.ID, c.CurrentRevisionID)
		if err != nil {
			return mcpcmd.Item{}, safeOperationError(err)
		}
		if !found {
			return mcpcmd.Item{}, mcpcmd.ErrUnavailable
		}
		providers, err := s.configured.ProviderIDs(ctx)
		if err != nil {
			return mcpcmd.Item{}, safeOperationError(err)
		}
		if err := s.validateRevision(r, providers); err != nil {
			return mcpcmd.Item{}, err
		}
	}
	c.Enabled = request.Enabled && !deleted
	c.Deleted = deleted
	return s.save(ctx, c, nil, request.ExpectedVersion, false, request.Authority)
}

func (s *Definitions) managed(ctx context.Context, id string, version uint64) (mcpcmd.Connection, error) {
	c, found, err := s.store.GetMCPConnection(ctx, id)
	if err != nil {
		return mcpcmd.Connection{}, safeOperationError(err)
	}
	if !found {
		configured, err := s.configured.MCPDefinitions(ctx)
		if err != nil {
			return mcpcmd.Connection{}, safeOperationError(err)
		}
		for _, item := range configured {
			if item.Connection.ID == id {
				return mcpcmd.Connection{}, mcpcmd.ErrForbidden
			}
		}
		return mcpcmd.Connection{}, mcpcmd.ErrNotFound
	}
	if c.Source != mcpcmd.SourceManaged {
		return mcpcmd.Connection{}, mcpcmd.ErrForbidden
	}
	if version == 0 || c.Version != version || c.Deleted {
		return mcpcmd.Connection{}, mcpcmd.ErrConflict
	}
	return c, nil
}

// Inventory returns the active configured and managed definitions.
func (s *Definitions) Inventory(ctx context.Context) ([]mcpcmd.Item, error) {
	return s.InventoryByScope(ctx, mcpcmd.InventoryActive)
}

// InventoryByScope combines the requested lifecycle rows without precedence.
// Configured definitions are active reservations and never appear as deleted.
func (s *Definitions) InventoryByScope(ctx context.Context, scope mcpcmd.InventoryScope) ([]mcpcmd.Item, error) {
	if scope != mcpcmd.InventoryActive && scope != mcpcmd.InventoryDeleted && scope != mcpcmd.InventoryAll {
		return nil, mcpcmd.ErrInvalid
	}
	configured, err := s.configured.MCPDefinitions(ctx)
	if err != nil {
		return nil, safeOperationError(err)
	}
	connections, err := s.store.ListMCPConnections(ctx)
	if err != nil {
		return nil, safeOperationError(err)
	}
	var items []mcpcmd.Item
	if scope != mcpcmd.InventoryDeleted {
		items = append(items, configured...)
	}
	for i := range items {
		items[i].Connection.Source = mcpcmd.SourceConfig
		for _, c := range connections {
			if c.Source != mcpcmd.SourceConfig || c.PublicID != items[i].Connection.PublicID {
				continue
			}
			r, found, err := s.store.GetMCPRevision(ctx, c.ID, c.CurrentRevisionID)
			if err != nil || !found {
				return nil, mcpcmd.ErrUnavailable
			}
			items[i].Connection = c
			if items[i].Definition.Transport != mcpcmd.TransportStdio {
				items[i].Definition.OAuth = r.Definition.OAuth
				items[i].Definition.Scopes = append([]string(nil), r.Definition.Scopes...)
				if items[i].Definition.ConfigRevision == r.Definition.ConfigRevision && r.Definition.AuthBinding != nil {
					binding := *r.Definition.AuthBinding
					items[i].Definition.AuthBinding = &binding
				}
			}
		}
		items[i].Status, items[i].ToolCount = mcpcmd.StatusPending, 0
		status, count, err := s.catalog.MCPHealth(ctx, items[i].Connection)
		switch {
		case err != nil || status == mcpcmd.StatusUnavailable:
			items[i].Status = mcpcmd.StatusUnavailable
		case status == mcpcmd.StatusReady && count >= 0:
			items[i].Status, items[i].ToolCount = status, count
		case status == mcpcmd.StatusAuthRequired || status == mcpcmd.StatusDisconnected:
			items[i].Status = status
		}
	}
	for _, c := range connections {
		if c.Source == mcpcmd.SourceConfig {
			continue
		}
		if (scope == mcpcmd.InventoryActive && c.Deleted) || (scope == mcpcmd.InventoryDeleted && !c.Deleted) {
			continue
		}
		item, err := s.item(ctx, c)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	counts := make(map[string]int, len(items))
	for _, item := range items {
		if item.Connection.Deleted {
			continue
		}
		counts[item.Connection.PublicID]++
	}
	for i := range items {
		if !items[i].Connection.Deleted && counts[items[i].Connection.PublicID] > 1 {
			items[i].Status = mcpcmd.StatusConflict
			items[i].ToolCount = 0
		}
		s.attachLastDiagnostic(&items[i])
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Connection.PublicID == items[j].Connection.PublicID {
			return items[i].Connection.Source < items[j].Connection.Source
		}
		return items[i].Connection.PublicID < items[j].Connection.PublicID
	})
	return items, nil
}

// Detail returns one exact managed definition, including a passive tombstone.
// Deleted rows do not consult runtime health and expose no protected values.
func (s *Definitions) Detail(ctx context.Context, connectionID string) (mcpcmd.Item, error) {
	if connectionID == "" || len(connectionID) > 256 {
		return mcpcmd.Item{}, mcpcmd.ErrInvalid
	}
	c, found, err := s.store.GetMCPConnection(ctx, connectionID)
	if err != nil {
		return mcpcmd.Item{}, safeOperationError(err)
	}
	if !found {
		return mcpcmd.Item{}, mcpcmd.ErrNotFound
	}
	if c.Source != mcpcmd.SourceManaged {
		return mcpcmd.Item{}, mcpcmd.ErrForbidden
	}
	item, err := s.item(ctx, c)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	s.attachLastDiagnostic(&item)
	return item, nil
}

// Probe validates and discovers a candidate without publishing or saving it.
func (s *Definitions) Probe(ctx context.Context, request mcpcmd.CreateDefinition) (mcpcmd.Item, error) {
	if err := s.store.CheckMCPAuthority(ctx, request.Authority); err != nil {
		return mcpcmd.Item{}, safeOperationError(err)
	}
	c := mcpcmd.Connection{ID: rand.Text(), CurrentRevisionID: rand.Text(), UpdatedAt: request.Authority.At}
	r, err := s.prepare(ctx, nil, c, request.Definition, request.Values)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	return s.probeRevision(ctx, r)
}

// ProbeUpdate checks an edit against its exact retained revision without saving
// a definition, selecting capabilities, or treating discovery as published Ready.
func (s *Definitions) ProbeUpdate(ctx context.Context, request mcpcmd.UpdateDefinition) (mcpcmd.Item, error) {
	if err := s.store.CheckMCPAuthority(ctx, request.Authority); err != nil {
		return mcpcmd.Item{}, safeOperationError(err)
	}
	_, r, err := s.prepareUpdate(ctx, request)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	return s.probeRevision(ctx, r)
}

func (s *Definitions) probeRevision(ctx context.Context, r mcpcmd.Revision) (mcpcmd.Item, error) {
	item := mcpcmd.Item{Definition: r.Definition, Status: mcpcmd.StatusPending}
	count, err := s.probe.ProbeMCP(ctx, r)
	if err != nil || count < 0 {
		item.Status = mcpcmd.StatusUnavailable
		if errors.Is(err, mcpcmd.ErrAuthRequired) {
			item.Status = mcpcmd.StatusAuthRequired
			return item, mcpcmd.ErrAuthRequired
		}
		if errors.Is(err, mcpcmd.ErrDisconnected) {
			item.Status = mcpcmd.StatusDisconnected
			return item, mcpcmd.ErrDisconnected
		}
		return item, mcpcmd.ErrUnavailable
	}
	item.ToolCount = count
	return item, nil
}
