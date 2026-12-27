package sshconnections

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/baldaworks/balda/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

// Service owns validation, public projections and SSH key protection.
type Service struct {
	store     Store
	protector *secrets.Protector
	transport Transport
}

// NewService uses only the SSH key protector supplied by the application.
func NewService(store Store, protector *secrets.Protector, transport Transport) *Service {
	return &Service{store: store, protector: protector, transport: transport}
}

// List returns public active connections. Reading never opens a private key.
func (s *Service) List(ctx context.Context) ([]Connection, error) {
	records, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]Connection, 0, len(records))
	for _, r := range records {
		items = append(items, r.Connection)
	}
	return items, nil
}

// Get returns an active endpoint without credentials.
func (s *Service) Get(ctx context.Context, id string) (Connection, error) {
	r, err := s.store.Get(ctx, id)
	if err != nil {
		return Connection{}, err
	}
	return r.Connection, nil
}

// References lists provider IDs holding the connection, including disabled providers.
func (s *Service) References(ctx context.Context, id string) ([]string, error) {
	return s.store.References(ctx, id)
}

// Create requires the operator to supply the independently verified fingerprint.
func (s *Service) Create(ctx context.Context, in CreateInput, audit usercmd.AuditEvent) (Connection, error) {
	defer clear(in.PrivateKey)
	r := Record{
		Connection: Connection{
			ID: uuid.NewString(), Name: strings.TrimSpace(in.Name),
			Host: strings.TrimSpace(in.Host), User: strings.TrimSpace(in.User), Port: in.Port,
			Fingerprint: strings.TrimSpace(in.Fingerprint), Version: 1,
		},
		KeyVersion: 1,
	}
	if err := validate(r.Connection); err != nil {
		return Connection{}, err
	}
	if err := s.seal(&r, in.PrivateKey); err != nil {
		return Connection{}, err
	}
	return s.commit(ctx, r, audit, "created")
}

// Update can rename an endpoint or rotate its key for the next connection.
func (s *Service) Update(ctx context.Context, id string, expectedVersion int64, in UpdateInput, audit usercmd.AuditEvent) (Connection, error) {
	defer clear(in.PrivateKey)
	r, err := s.forChange(ctx, id, expectedVersion)
	if err != nil {
		return Connection{}, err
	}
	r.Name = strings.TrimSpace(in.Name)
	if err := validate(r.Connection); err != nil {
		return Connection{}, err
	}
	action := "renamed"
	if len(in.PrivateKey) != 0 {
		r.KeyVersion++
		if err := s.seal(&r, in.PrivateKey); err != nil {
			return Connection{}, err
		}
		action = "key_rotated"
	}
	return s.commit(ctx, r, audit, action)
}

// Delete retires the ID and discards the key in the same transaction.
func (s *Service) Delete(ctx context.Context, id string, expectedVersion int64, audit usercmd.AuditEvent) error {
	r, err := s.forChange(ctx, id, expectedVersion)
	if err != nil {
		return err
	}
	r.Deleted = true
	r.Ciphertext = nil
	_, err = s.commit(ctx, r, audit, "deleted")
	return err
}

func (s *Service) forChange(ctx context.Context, id string, expected int64) (Record, error) {
	r, err := s.store.Get(ctx, id)
	if err != nil {
		return Record{}, err
	}
	if expected != r.Version || expected < 1 || expected == math.MaxInt64 {
		return Record{}, ErrConflict
	}
	r.Version++
	return r, nil
}

func (s *Service) commit(ctx context.Context, r Record, audit usercmd.AuditEvent, reason string) (Connection, error) {
	audit.Action = usercmd.AuditActionSSHConnectionChanged
	audit.TargetType = usercmd.AuditTargetSSHConnection
	audit.TargetID = r.ID
	audit.Outcome = usercmd.AuditOutcomeSucceeded
	audit.Reason = reason
	if err := usercmd.ValidateAuditEvent(audit); err != nil {
		return Connection{}, ErrInvalid
	}
	err := s.store.Apply(ctx, Mutation{ExpectedVersion: r.Version - 1, Record: r, Audit: audit})
	if err != nil {
		return Connection{}, err
	}
	return r.Connection, nil
}

// ValidateCredentials checks retained keys locally at startup and preflight.
func (s *Service) ValidateCredentials(ctx context.Context) error {
	records, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	for _, r := range records {
		if _, err := s.signer(r); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) signer(r Record) (ssh.Signer, error) {
	if r.Deleted || validate(r.Connection) != nil || r.KeyVersion < 1 || r.KeyVersion > r.Version {
		return nil, ErrUnavailable
	}
	key, err := s.protector.Open(r.Ciphertext, keyAAD(r))
	if err != nil {
		return nil, ErrUnavailable
	}
	defer clear(key)
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, ErrUnavailable
	}
	return signer, nil
}

func (s *Service) seal(r *Record, key []byte) error {
	if len(key) == 0 || len(key) > 64<<10 {
		return fmt.Errorf("%w: private key", ErrInvalid)
	}
	if _, err := ssh.ParsePrivateKey(key); err != nil {
		return fmt.Errorf("%w: private key", ErrInvalid)
	}
	payload, err := s.protector.Seal(key, keyAAD(*r))
	if err != nil {
		return ErrUnavailable
	}
	r.Ciphertext = payload
	return nil
}

// Name and record version can change independently of the key. Binding the
// complete immutable endpoint also prevents retargeting a stored credential.
func keyAAD(r Record) []byte {
	data, _ := json.Marshal([]any{r.ID, r.KeyVersion, r.Host, r.Port, r.User, r.Fingerprint})
	return data
}

var (
	hostLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	userName  = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.@-]{0,127}$`)
)

func validate(c Connection) error {
	switch {
	case c.Name == "" || len(c.Name) > 128 || !utf8.ValidString(c.Name) || strings.IndexFunc(c.Name, unicode.IsControl) >= 0:
		return fmt.Errorf("%w: name", ErrInvalid)
	case !validHost(c.Host):
		return fmt.Errorf("%w: host", ErrInvalid)
	case c.Port < 1 || c.Port > 65535:
		return fmt.Errorf("%w: port", ErrInvalid)
	case !userName.MatchString(c.User):
		return fmt.Errorf("%w: user", ErrInvalid)
	}
	digest, ok := strings.CutPrefix(c.Fingerprint, "SHA256:")
	raw, err := base64.RawStdEncoding.Strict().DecodeString(digest)
	if !ok || len(digest) != 43 || err != nil || len(raw) != 32 {
		return fmt.Errorf("%w: fingerprint", ErrInvalid)
	}
	return nil
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}
