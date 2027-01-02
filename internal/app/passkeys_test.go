package app

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
)

var (
	passkeySite  = domain.PasskeySite{Domain: "vv.example.com", Origin: "https://vv.example.com"}
	passkeyOther = domain.PasskeySite{Domain: "localhost", Origin: "http://localhost:8080"}
)

type fakePasskeyStore struct {
	PasskeyStore
	passkeys []domain.Passkey
	sessions []domain.NewSession
	deleted  bool
}

func (f *fakePasskeyStore) ListPasskeys(context.Context) ([]domain.Passkey, error) {
	return f.passkeys, nil
}

func (f *fakePasskeyStore) AddPasskey(_ context.Context, _ string, passkey domain.Passkey, _ time.Time) (domain.Passkey, error) {
	passkey.ID = int64(len(f.passkeys) + 1)
	f.passkeys = append(f.passkeys, passkey)
	return passkey, nil
}

func (f *fakePasskeyStore) AddPasskeySession(_ context.Context, _ domain.Passkey, session domain.NewSession, _ time.Time) error {
	if f.deleted {
		return domain.ErrNotFound
	}
	f.sessions = append(f.sessions, session)
	return nil
}

// The fake accepts the response "ok" and signs in with the first passkey it is given.
type fakePasskeyVerifier struct {
	handle     []byte
	registered []domain.Passkey
}

func (f *fakePasskeyVerifier) BeginRegistration(
	_ domain.PasskeySite, _ string, handle []byte, registered []domain.Passkey,
) ([]byte, []byte, error) {
	f.handle, f.registered = handle, registered
	return []byte("{}"), []byte("state"), nil
}

func (f *fakePasskeyVerifier) FinishRegistration(_ domain.PasskeySite, state, response []byte) (domain.PasskeyCredential, error) {
	if string(state) != "state" || string(response) != "ok" {
		return domain.PasskeyCredential{}, domain.ErrPasskeyRejected
	}
	return domain.PasskeyCredential{UserHandle: f.handle}, nil
}

func (f *fakePasskeyVerifier) BeginLogin(domain.PasskeySite) ([]byte, []byte, error) {
	return []byte("{}"), []byte("state"), nil
}

func (f *fakePasskeyVerifier) FinishLogin(_ domain.PasskeySite, state, response []byte, registered []domain.Passkey) (domain.Passkey, error) {
	if string(state) != "state" || string(response) != "ok" || len(registered) == 0 {
		return domain.Passkey{}, domain.ErrPasskeyRejected
	}
	return registered[0], nil
}

type passkeyFixture struct {
	authFixture
	passkeys *fakePasskeyStore
	verifier *fakePasskeyVerifier
}

func newPasskeyFixture(t *testing.T) passkeyFixture {
	t.Helper()
	f := passkeyFixture{passkeys: &fakePasskeyStore{}, verifier: &fakePasskeyVerifier{}}
	f.authFixture = newAuthFixture(t, func(opts *AuthOptions) {
		opts.Passkeys, opts.PasskeyVerifier = f.passkeys, f.verifier
	}).configured(t)
	return f
}

func (f passkeyFixture) begin(password string) (PasskeyCeremony, error) {
	return f.auth.BeginPasskeyRegistration(context.Background(), PasskeyRegistration{
		Site: passkeySite, SessionToken: "session", Name: " Phone ", CurrentPassword: password, Source: sourceA,
	})
}

func (f passkeyFixture) add(t *testing.T) domain.Passkey {
	t.Helper()
	ceremony, err := f.begin("correct-password")
	if err != nil {
		t.Fatal(err)
	}
	added, err := f.auth.FinishPasskeyRegistration(context.Background(), passkeySite, "session", ceremony.ID, []byte("ok"))
	if err != nil {
		t.Fatal(err)
	}
	return added
}

func TestPasskeyRegistrationKeepsNameDomainAndHandle(t *testing.T) {
	f := newPasskeyFixture(t)
	first := f.add(t)
	if first.Name != "Phone" || first.Domain != passkeySite.Domain || len(first.Credential.UserHandle) != passkeyUserHandleBytes {
		t.Errorf("passkey = %+v", first)
	}
	second := f.add(t)
	if string(second.Credential.UserHandle) != string(first.Credential.UserHandle) || len(f.verifier.registered) != 1 {
		t.Errorf("二つ目の登録が一つ目の利用者を引き継がない: %+v", second)
	}
}

func TestPasskeyRegistrationWrongPasswordSharesLoginThrottle(t *testing.T) {
	f := newPasskeyFixture(t)
	for range loginFailureLimit {
		if _, err := f.begin("wrong"); !errors.Is(err, domain.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
	}
	if _, err := login(f.authFixture, "owner", "correct-password", sourceA); !errors.Is(err, domain.ErrLoginThrottled) {
		t.Errorf("Login err = %v, want ErrLoginThrottled", err)
	}
}

func TestPasskeyRegistrationRejectsForeignCeremony(t *testing.T) {
	for name, tc := range map[string]struct {
		site    domain.PasskeySite
		session string
		wait    time.Duration
	}{
		"別のアドレス":  {site: passkeyOther, session: "session"},
		"別のセッション": {site: passkeySite, session: "other"},
		"期限切れ":    {site: passkeySite, session: "session", wait: passkeyCeremonyLifetime},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPasskeyFixture(t)
			ceremony, err := f.begin("correct-password")
			if err != nil {
				t.Fatal(err)
			}
			f.clock.Advance(tc.wait)
			_, err = f.auth.FinishPasskeyRegistration(context.Background(), tc.site, tc.session, ceremony.ID, []byte("ok"))
			if !errors.Is(err, domain.ErrPasskeyRejected) || len(f.passkeys.passkeys) != 0 {
				t.Errorf("err = %v, passkeys = %v", err, f.passkeys.passkeys)
			}
		})
	}
}

func TestPasskeyLoginIssuesSessionOnce(t *testing.T) {
	f := newPasskeyFixture(t)
	f.add(t)
	ctx := context.Background()
	previous, err := login(f.authFixture, "owner", "correct-password", sourceA)
	if err != nil {
		t.Fatal(err)
	}
	ceremony, err := f.auth.BeginPasskeyLogin(ctx, passkeySite)
	if err != nil {
		t.Fatal(err)
	}
	session, err := f.auth.FinishPasskeyLogin(ctx, passkeySite, ceremony.ID, []byte("ok"), previous.Token)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.NewSession{Token: session.Token, AccountVersion: 1, ReplaceToken: previous.Token}
	if len(f.passkeys.sessions) != 1 || f.passkeys.sessions[0] != want || !validTokenFormat(session.Token) {
		t.Errorf("sessions = %+v, want %+v", f.passkeys.sessions, want)
	}
	if _, err := f.auth.FinishPasskeyLogin(ctx, passkeySite, ceremony.ID, []byte("ok"), ""); !errors.Is(err, domain.ErrPasskeyRejected) {
		t.Errorf("使い終えた手続き: err = %v, want ErrPasskeyRejected", err)
	}
}

func TestPasskeyLoginIsLimitedToItsDomain(t *testing.T) {
	f := newPasskeyFixture(t)
	f.add(t)
	ctx := context.Background()
	for site, want := range map[domain.PasskeySite]bool{passkeySite: true, passkeyOther: false} {
		if got, err := f.auth.PasskeyLoginAvailable(ctx, site); err != nil || got != want {
			t.Errorf("PasskeyLoginAvailable(%s) = %v, %v", site.Domain, got, err)
		}
	}
	ceremony, err := f.auth.BeginPasskeyLogin(ctx, passkeyOther)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.auth.FinishPasskeyLogin(ctx, passkeyOther, ceremony.ID, []byte("ok"), ""); !errors.Is(err, domain.ErrPasskeyRejected) {
		t.Errorf("err = %v, want ErrPasskeyRejected", err)
	}
}

func TestPasskeyLoginRejectsPasskeyDeletedMeanwhile(t *testing.T) {
	f := newPasskeyFixture(t)
	f.add(t)
	f.passkeys.deleted = true
	ceremony, err := f.auth.BeginPasskeyLogin(context.Background(), passkeySite)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.auth.FinishPasskeyLogin(context.Background(), passkeySite, ceremony.ID, []byte("ok"), ""); !errors.Is(err, domain.ErrPasskeyRejected) {
		t.Errorf("err = %v, want ErrPasskeyRejected", err)
	}
}

func TestPasskeyCeremoniesDropOldestAtLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	c := passkeyCeremonies{limit: 2, pending: map[string]passkeyCeremony{}}
	for i := range 3 {
		c.add(strconv.Itoa(i), passkeyCeremony{expires: now.Add(time.Minute)}, now)
	}
	for id, want := range map[string]bool{"0": false, "1": true, "2": true} {
		if _, ok := c.take(id, now); ok != want {
			t.Errorf("take(%s) = %v, want %v", id, ok, want)
		}
	}
}
