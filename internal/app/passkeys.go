package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sync"
	"time"

	"github.com/syudead/vv/internal/domain"
)

const (
	passkeyCeremonyLifetime = 5 * time.Minute
	// Anyone can begin a sign-in, so the oldest ceremony makes room for a new one.
	maxPasskeyCeremonies   = 1000
	passkeyUserHandleBytes = 32
)

// PasskeyStore keeps the registered passkeys; ErrSessionNotValid and ErrNotFound report lost races.
type PasskeyStore interface {
	ListPasskeys(ctx context.Context) ([]domain.Passkey, error)
	// AddPasskey stores only while sessionToken is still a current session.
	AddPasskey(ctx context.Context, sessionToken string, passkey domain.Passkey, now time.Time) (domain.Passkey, error)
	// Deleting an absent passkey is a no-op.
	DeletePasskey(ctx context.Context, id int64) error
	// AddPasskeySession records the passkey's use and adds the session in one step; ErrNotFound when it was deleted.
	AddPasskeySession(ctx context.Context, passkey domain.Passkey, session domain.NewSession, now time.Time) error
}

// PasskeyVerifier runs the WebAuthn ceremonies; state is opaque and failures of the response wrap ErrPasskeyRejected.
type PasskeyVerifier interface {
	BeginRegistration(site domain.PasskeySite, username string, userHandle []byte, registered []domain.Passkey) (options, state []byte, err error)
	FinishRegistration(site domain.PasskeySite, state, response []byte) (domain.PasskeyCredential, error)
	BeginLogin(site domain.PasskeySite) (options, state []byte, err error)
	FinishLogin(site domain.PasskeySite, state, response []byte, registered []domain.Passkey) (domain.Passkey, error)
}

// PasskeyCeremony is handed to the browser; the ID returns with its response.
type PasskeyCeremony struct {
	ID string
	// Options is the WebAuthn options JSON.
	Options []byte
}

type PasskeyRegistration struct {
	Site            domain.PasskeySite
	SessionToken    string
	Name            string
	CurrentPassword string
	Source          netip.Addr
}

type passkeyCeremony struct {
	site    domain.PasskeySite
	state   []byte
	expires time.Time
	// Registration only: the name to save and the session that began it.
	name         string
	sessionToken string
}

// passkeyCeremonies holds unfinished ceremonies in memory; each is taken once, so a response cannot be replayed.
type passkeyCeremonies struct {
	mu      sync.Mutex
	limit   int
	pending map[string]passkeyCeremony
	// Oldest first; every ceremony has the same lifetime.
	order []string
}

func (c *passkeyCeremonies) add(id string, ceremony passkeyCeremony, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.order) > 0 {
		oldest, ok := c.pending[c.order[0]]
		if ok && oldest.expires.After(now) && len(c.order) < c.limit {
			break
		}
		delete(c.pending, c.order[0])
		c.order = c.order[1:]
	}
	c.pending[id] = ceremony
	c.order = append(c.order, id)
}

func (c *passkeyCeremonies) take(id string, now time.Time) (passkeyCeremony, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ceremony, ok := c.pending[id]
	delete(c.pending, id)
	return ceremony, ok && ceremony.expires.After(now)
}

func (a *Auth) beginCeremony(options []byte, ceremony passkeyCeremony) (PasskeyCeremony, error) {
	id, err := a.newSessionToken()
	if err != nil {
		return PasskeyCeremony{}, err
	}
	now := a.now()
	ceremony.expires = now.Add(passkeyCeremonyLifetime)
	a.ceremonies.add(id, ceremony, now)
	return PasskeyCeremony{ID: id, Options: options}, nil
}

// passkeysAt returns the passkeys a browser can use at the site.
func (a *Auth) passkeysAt(ctx context.Context, site domain.PasskeySite) ([]domain.Passkey, error) {
	all, err := a.passkeys.ListPasskeys(ctx)
	if err != nil {
		return nil, err
	}
	var here []domain.Passkey
	for _, passkey := range all {
		if passkey.Domain == site.Domain {
			here = append(here, passkey)
		}
	}
	return here, nil
}

// PasskeyLoginAvailable reports whether a passkey is registered for the site.
func (a *Auth) PasskeyLoginAvailable(ctx context.Context, site domain.PasskeySite) (bool, error) {
	here, err := a.passkeysAt(ctx, site)
	return len(here) > 0, err
}

func (a *Auth) ListPasskeys(ctx context.Context) ([]domain.Passkey, error) {
	return a.passkeys.ListPasskeys(ctx)
}

// DeletePasskey keeps the sessions it started; changing the password ends them.
func (a *Auth) DeletePasskey(ctx context.Context, id int64) error {
	return a.passkeys.DeletePasskey(ctx, id)
}

// BeginPasskeyRegistration re-verifies the password under the login throttle: a passkey outlives the session that
// adds it, so the session alone must not be enough.
func (a *Auth) BeginPasskeyRegistration(ctx context.Context, req PasskeyRegistration) (PasskeyCeremony, error) {
	name, err := domain.NormalizePasskeyName(req.Name)
	if err != nil {
		return PasskeyCeremony{}, err
	}
	var account domain.Account
	err = a.throttled(req.Source, func() error {
		account, err = a.store.Account(ctx)
		if err != nil {
			return err
		}
		if err := a.acquireVerifySlot(ctx, a.verifyWait); err != nil {
			return err
		}
		defer a.releaseVerifySlot()
		return a.matchPassword(req.CurrentPassword, account.PasswordHash)
	})
	if err != nil {
		return PasskeyCeremony{}, err
	}

	here, err := a.passkeysAt(ctx, req.Site)
	if err != nil {
		return PasskeyCeremony{}, err
	}
	handle, err := a.passkeyUserHandle(here)
	if err != nil {
		return PasskeyCeremony{}, err
	}
	options, state, err := a.verifier.BeginRegistration(req.Site, account.Username, handle, here)
	if err != nil {
		return PasskeyCeremony{}, err
	}
	return a.beginCeremony(options, passkeyCeremony{
		site: req.Site, state: state, name: name, sessionToken: req.SessionToken,
	})
}

// passkeyUserHandle is random per installation and site: authenticators replace a passkey with the same domain and
// handle, which two VVMDMs on localhost would otherwise do to each other.
func (a *Auth) passkeyUserHandle(registered []domain.Passkey) ([]byte, error) {
	if len(registered) > 0 {
		return registered[0].Credential.UserHandle, nil
	}
	handle := make([]byte, passkeyUserHandleBytes)
	if _, err := io.ReadFull(a.random, handle); err != nil {
		return nil, fmt.Errorf("cannot create a passkey user handle: %w", err)
	}
	return handle, nil
}

func (a *Auth) FinishPasskeyRegistration(
	ctx context.Context, site domain.PasskeySite, sessionToken, ceremonyID string, response []byte,
) (domain.Passkey, error) {
	now := a.now()
	ceremony, ok := a.ceremonies.take(ceremonyID, now)
	if !ok || ceremony.site != site || ceremony.sessionToken == "" || ceremony.sessionToken != sessionToken {
		return domain.Passkey{}, domain.ErrPasskeyRejected
	}
	credential, err := a.verifier.FinishRegistration(site, ceremony.state, response)
	if err != nil {
		return domain.Passkey{}, err
	}
	return a.passkeys.AddPasskey(ctx, sessionToken,
		domain.Passkey{Name: ceremony.name, Domain: site.Domain, Credential: credential}, now)
}

func (a *Auth) BeginPasskeyLogin(_ context.Context, site domain.PasskeySite) (PasskeyCeremony, error) {
	options, state, err := a.verifier.BeginLogin(site)
	if err != nil {
		return PasskeyCeremony{}, err
	}
	return a.beginCeremony(options, passkeyCeremony{site: site, state: state})
}

// FinishPasskeyLogin skips the login throttle: a signature cannot be guessed, and a stale passkey must not lock out
// the password.
func (a *Auth) FinishPasskeyLogin(
	ctx context.Context, site domain.PasskeySite, ceremonyID string, response []byte, currentToken string,
) (Session, error) {
	now := a.now()
	ceremony, ok := a.ceremonies.take(ceremonyID, now)
	if !ok || ceremony.site != site || ceremony.sessionToken != "" {
		return Session{}, domain.ErrPasskeyRejected
	}
	// Read the version before verifying so a concurrent credential change invalidates the new session.
	account, err := a.store.Account(ctx)
	if errors.Is(err, domain.ErrAccountNotConfigured) {
		return Session{}, domain.ErrPasskeyRejected
	}
	if err != nil {
		return Session{}, err
	}
	here, err := a.passkeysAt(ctx, site)
	if err != nil {
		return Session{}, err
	}
	used, err := a.verifier.FinishLogin(site, ceremony.state, response, here)
	if err != nil {
		return Session{}, err
	}
	token, err := a.newSessionToken()
	if err != nil {
		return Session{}, err
	}
	err = a.passkeys.AddPasskeySession(ctx, used, domain.NewSession{
		Token: token, AccountVersion: account.Version, ReplaceToken: replaceableToken(currentToken),
	}, now)
	if errors.Is(err, domain.ErrNotFound) {
		return Session{}, domain.ErrPasskeyRejected
	}
	if err != nil {
		return Session{}, err
	}
	return Session{Token: token, ExpiresAt: sessionExpiry(now)}, nil
}
