package security

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/go-webauthn/webauthn/protocol"
	libwebauthn "github.com/go-webauthn/webauthn/webauthn"
)

// BeginPasskeyLogin issues a userless challenge bound to this browser session.
func (s *Service) BeginPasskeyLogin(ctx context.Context, browser, csrf string) (CeremonyStart, error) {
	if s.webauthn == nil {
		return CeremonyStart{}, ErrMFAUnavailable
	}
	if browser == "" || csrf == "" {
		return CeremonyStart{}, ErrForbidden
	}
	options, state, err := s.webauthn.library.BeginDiscoverableLogin(
		libwebauthn.WithLoginOrigin(s.webauthn.origin), libwebauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return CeremonyStart{}, ErrMFAUnavailable
	}
	token, err := randomValue(s.random, 32)
	if err != nil {
		return CeremonyStart{}, err
	}
	now := s.now().UTC()
	state.Expires = now.Add(s.config.CeremonyTTL)
	data, err := json.Marshal(state)
	if err != nil {
		return CeremonyStart{}, err
	}
	login := usercmd.PasskeyLogin{
		TokenDigest: digest(token), BrowserDigest: digest(browser), CSRFDigest: digest(csrf),
		Data: data, CreatedAt: now, ExpiresAt: state.Expires,
	}
	if err := s.store.CreatePasskeyLogin(ctx, login); err != nil {
		return CeremonyStart{}, err
	}
	_, _ = s.store.DeleteExpiredPasskeyLogins(ctx, now, 100)
	return CeremonyStart{Transaction: token, Options: options}, nil
}

// FinishPasskeyLogin verifies a discoverable assertion before granting any session.
func (s *Service) FinishPasskeyLogin(ctx context.Context, transaction, browser, csrf string, response []byte) (Credentials, error) {
	if s.webauthn == nil {
		return Credentials{}, ErrMFAUnavailable
	}
	raw, err := base64.RawURLEncoding.DecodeString(transaction)
	if err != nil || len(raw) != 32 || browser == "" || csrf == "" {
		return Credentials{}, ErrUnauthenticated
	}
	v := verifiedMFA{now: s.now().UTC()}
	data, err := s.store.ConsumePasskeyLogin(ctx, digest(transaction), digest(browser), digest(csrf), v.now)
	if err != nil {
		return Credentials{}, passkeyStoreError(err)
	}
	var state libwebauthn.SessionData
	if json.Unmarshal(data, &state) != nil || len(state.UserID) != 0 || len(state.AllowedCredentialIDs) != 0 {
		return Credentials{}, ErrUnauthenticated
	}
	request, err := s.webauthn.request(state, response)
	if err != nil {
		return Credentials{}, err
	}
	// The library wraps all lookup errors as invalid responses. Keep storage
	// outages separately so the API can signal a retry without exposing details.
	var lookupErr error
	lookup := func(rawID, handle []byte) (libwebauthn.User, error) {
		v.user, v.profile, lookupErr = s.passkeyOwner(ctx, rawID, handle)
		if lookupErr != nil {
			return nil, lookupErr
		}
		return s.webauthn.assertionUser(v.user, v.profile.Credential)
	}
	_, credential, err := s.webauthn.library.FinishPasskeyLogin(lookup, state, request)
	if lookupErr != nil {
		return Credentials{}, passkeyStoreError(lookupErr)
	}
	if err != nil {
		return Credentials{}, ErrUnauthenticated
	}
	key := v.profile.Credential
	credential, err = checkedCredential(credential, key, false)
	if err != nil {
		return Credentials{}, err
	}
	v.key, err = s.webauthn.credential(v.user.ID, key.ID, credential, key.CreatedAt, v.now)
	if err != nil {
		return Credentials{}, err
	}
	return s.issueVerifiedSession(ctx, v, usercmd.AuditActionPasskeyLoginSucceeded, "passkey login")
}

func (s *Service) passkeyOwner(ctx context.Context, rawID, handle []byte) (usercmd.User, usercmd.MFAProfile, error) {
	if len(handle) == 0 || len(handle) > 64 || !utf8.Valid(handle) || bytes.IndexByte(handle, 0) >= 0 || len(rawID) == 0 || len(rawID) > 1024 {
		return usercmd.User{}, usercmd.MFAProfile{}, ErrUnauthenticated
	}
	user, found, err := s.store.GetUser(ctx, string(handle))
	if err != nil {
		return usercmd.User{}, usercmd.MFAProfile{}, err
	}
	if !found || user.ID != string(handle) || user.Role != usercmd.RoleAdministrator || user.Status != usercmd.StatusActive {
		return usercmd.User{}, usercmd.MFAProfile{}, ErrUnauthenticated
	}
	profile, err := s.store.GetMFAProfile(ctx, user.ID)
	if err != nil {
		return usercmd.User{}, usercmd.MFAProfile{}, err
	}
	if !profile.Enabled || profile.UserID != user.ID || !bytes.Equal(profile.Credential.CredentialID, rawID) {
		return usercmd.User{}, usercmd.MFAProfile{}, ErrUnauthenticated
	}
	return user, profile, nil
}

func passkeyStoreError(err error) error {
	switch {
	case errors.Is(err, usercmd.ErrInvalid), errors.Is(err, usercmd.ErrSessionUnavailable),
		errors.Is(err, usercmd.ErrNotFound), errors.Is(err, usercmd.ErrForbidden), errors.Is(err, usercmd.ErrConflict):
		return ErrUnauthenticated
	default:
		return err
	}
}
