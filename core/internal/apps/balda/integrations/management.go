package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/google/uuid"
)

type ManagementStore interface {
	CheckAuthority(ctx context.Context, actor integrationcmd.Authority) error
	Commit(ctx context.Context, change integrationcmd.Mutation) error
	List(ctx context.Context) ([]integrationcmd.Record, error)
	Get(ctx context.Context, id integrationcmd.ID) (integrationcmd.Record, error)
	CredentialsFor(ctx context.Context, rev integrationcmd.Revision) ([]integrationcmd.ProtectedCredential, error)
}

type Live interface {
	Apply(ctx context.Context, revision integrationcmd.Revision) error
	Publish(record integrationcmd.Record) error
	Status(id integrationcmd.ID) (integrationcmd.Status, bool)
}

// Verify performs identity discovery only. It cannot register callbacks.
type Verify func(ctx context.Context, options integrationcmd.Options, keys map[string]string) (string, error)
type ProviderSelection func(ctx context.Context, id string) (assigned, selectable bool, err error)

type Service struct {
	selection   ProviderSelection
	store       ManagementStore
	live        Live
	credentials *Credentials
	gateway     string
	verify      map[string]Verify
}

func NewService(store ManagementStore, live Live, credentials *Credentials, gateway string, verify map[string]Verify, selection ProviderSelection) *Service {
	return &Service{selection: selection, store: store, live: live, credentials: credentials, gateway: strings.TrimRight(gateway, "/"), verify: verify}
}

func (s *Service) existing(ctx context.Context, expected integrationcmd.Revision) (integrationcmd.Record, error) {
	r, err := s.store.Get(ctx, expected.ID)
	if err != nil {
		return r, err
	}
	if r.Deleted {
		return r, integrationcmd.ErrNotFound
	}
	if r.Version != expected.Version {
		return r, integrationcmd.ErrConflict
	}
	return r, nil
}

func (s *Service) prepare(ctx context.Context, a integrationcmd.Authority, input integrationcmd.Input) (integrationcmd.Mutation, error) {
	var m integrationcmd.Mutation
	if err := s.store.CheckAuthority(ctx, a); err != nil {
		return m, err
	}
	name := strings.TrimSpace(input.DisplayName)
	if name == "" || len([]rune(name)) > 120 || strings.ContainsAny(name, "\r\n\x00") {
		return m, field("display_name", "invalid")
	}
	verify := s.verify[input.ChannelType]
	if verify == nil {
		return m, field("channel_type", "invalid")
	}
	m.Action, m.Authority, m.Expected = integrationcmd.Create, a, input.Expected
	r := integrationcmd.Record{Revision: integrationcmd.Revision{ID: integrationcmd.ID(uuid.NewString()), Version: 1}, ChannelType: input.ChannelType}
	var err error
	if input.Expected.ID != "" {
		r, err = s.existing(ctx, input.Expected)
		if err != nil {
			return m, err
		}
		if r.ChannelType != input.ChannelType {
			return m, field("channel_type", "immutable")
		}
		m.Action = integrationcmd.Update
	} else if input.Expected.Version != 0 {
		return m, field("expected_version", "invalid")
	}
	if input.ProviderID != nil {
		r.ProviderID = *input.ProviderID
	}
	if m.Action == integrationcmd.Create || (input.ProviderID != nil && r.ProviderID != "") {
		assigned, selectable, err := s.selection(ctx, r.ProviderID)
		if err != nil {
			return m, integrationcmd.ErrUnavailable
		}
		if m.Action == integrationcmd.Create && !assigned {
			return m, field("provider_id", "default_required")
		}
		if r.ProviderID != "" && !selectable {
			return m, field("provider_id", "invalid")
		}
	}
	options, keys, err := s.normalize(ctx, r, input)
	if err != nil {
		return m, err
	}
	defer clear(keys)
	probe, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	account, err := verify(probe, options.Options, keys)
	if errors.Is(err, integrationcmd.ErrUnavailable) || probe.Err() != nil {
		return m, integrationcmd.ErrUnavailable
	}
	var problem integrationcmd.FieldError
	if errors.As(err, &problem) {
		return m, problem
	}
	if err != nil || account == "" {
		return m, field("credentials", "identity")
	}
	if r.AccountKey != "" && r.AccountKey != account {
		return m, field("credentials", "different_account")
	}
	all, err := s.store.List(ctx)
	if err != nil {
		return m, err
	}
	for _, other := range all {
		if other.Deleted || other.ChannelType != r.ChannelType {
			continue
		}
		key := other.AccountKey
		if key == "" && r.AccountKey == "" {
			// An offline import, including a disabled bot, still owns its
			// original account. Never let replacement credentials define it.
			key, err = s.importedAccount(probe, other, options.ServerURL, verify)
			if err != nil {
				return m, err
			}
		}
		if other.ID == r.ID && key != account {
			return m, field("credentials", "different_account")
		}
		if other.ID != r.ID && key == account {
			return m, integrationcmd.ErrDuplicate
		}
	}
	if m.Action == integrationcmd.Create {
		r.AccountKey = account
	} else {
		r.Version++
	}
	data, err := json.Marshal(options)
	if err != nil {
		return m, integrationcmd.ErrUnavailable
	}
	r.DisplayName, r.SettingsJSON, r.Enabled = name, string(data), input.Enabled
	m.Record = r
	for purpose, secret := range keys {
		raw := []byte(secret)
		frame, err := s.credentials.Protect(r.ID, purpose, raw)
		clear(raw)
		if err != nil {
			return m, integrationcmd.ErrUnavailable
		}
		m.Credentials = append(m.Credentials, frame)
	}
	return m, nil
}

// importedAccount runs only on an explicit check or save. Activation remains
// responsible for committing the verified identity with its subject scope.
func (s *Service) importedAccount(ctx context.Context, origin integrationcmd.Record, server string, verify Verify) (string, error) {
	var options integrationcmd.Options
	if json.Unmarshal([]byte(origin.SettingsJSON), &options) != nil {
		return "", integrationcmd.ErrUnavailable
	}
	if options.ServerURL != server {
		return "", nil
	}
	keys, err := s.savedKeys(ctx, origin.Revision)
	if err != nil {
		return "", err
	}
	defer clear(keys)
	key, err := verify(ctx, options, keys)
	if err != nil || key == "" {
		return "", integrationcmd.ErrUnavailable
	}
	return key, nil
}

func (s *Service) Check(ctx context.Context, a integrationcmd.Authority, in integrationcmd.Input) error {
	_, err := s.prepare(ctx, a, in)
	return err
}

func (s *Service) Save(ctx context.Context, a integrationcmd.Authority, in integrationcmd.Input) (integrationcmd.Item, error) {
	m, err := s.prepare(ctx, a, in)
	if err != nil {
		return integrationcmd.Item{}, err
	}
	return s.commit(ctx, m)
}

func (s *Service) Change(ctx context.Context, a integrationcmd.Authority, rev integrationcmd.Revision, action integrationcmd.Action, enabled bool) (integrationcmd.Item, error) {
	if err := s.store.CheckAuthority(ctx, a); err != nil {
		return integrationcmd.Item{}, err
	}
	r, err := s.existing(ctx, rev)
	if err != nil {
		return integrationcmd.Item{}, err
	}
	if action != integrationcmd.Select && action != integrationcmd.Delete {
		return integrationcmd.Item{}, field("action", "invalid")
	}
	r.Deleted = action == integrationcmd.Delete
	r.Enabled = enabled && !r.Deleted
	if r.Enabled && s.gateway == "" {
		if err := CheckOutboundRecord(r); err != nil {
			return integrationcmd.Item{}, err
		}
	}
	r.Version++
	return s.commit(ctx, integrationcmd.Mutation{Action: action, Authority: a, Record: r, Expected: rev})
}

func (s *Service) commit(ctx context.Context, m integrationcmd.Mutation) (integrationcmd.Item, error) {
	if err := s.store.Commit(ctx, m); err != nil {
		return integrationcmd.Item{}, err
	}
	r := m.Record
	// The caller may already have disconnected. Fence the old client immediately.
	if err := s.live.Publish(r); err != nil {
		return integrationcmd.Item{}, err
	}
	if r.Deleted {
		return integrationcmd.Item{}, nil
	}
	return s.project(r)
}

func (s *Service) Retry(ctx context.Context, a integrationcmd.Authority, expected integrationcmd.Revision) (integrationcmd.Item, error) {
	if err := s.store.CheckAuthority(ctx, a); err != nil {
		return integrationcmd.Item{}, err
	}
	r, err := s.existing(ctx, expected)
	if err != nil {
		return integrationcmd.Item{}, err
	}
	if !r.Enabled {
		return integrationcmd.Item{}, integrationcmd.ErrConflict
	}
	if s.gateway == "" {
		if err := CheckOutboundRecord(r); err != nil {
			return integrationcmd.Item{}, err
		}
	}
	if status, ok := s.live.Status(r.ID); ok && status.Revision == expected && status.Phase != integrationcmd.Failed {
		return integrationcmd.Item{}, integrationcmd.ErrConflict
	}
	if err := s.live.Apply(ctx, expected); err != nil {
		return integrationcmd.Item{}, err
	}
	return s.project(r)
}

func field(name, code string) error { return integrationcmd.FieldError{Field: name, Code: code} }
