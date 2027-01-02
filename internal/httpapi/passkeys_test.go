package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/store"
)

type fakePasskeys struct {
	err          error
	site         domain.PasskeySite
	registration PasskeyRegistration
	ceremonyID   string
	response     string
	current      string
	deleted      int64
}

func (f *fakePasskeys) PasskeyLoginAvailable(_ context.Context, site domain.PasskeySite) (bool, error) {
	f.site = site
	return true, f.err
}

func (f *fakePasskeys) BeginPasskeyLogin(_ context.Context, site domain.PasskeySite) (PasskeyCeremony, error) {
	f.site = site
	return PasskeyCeremony{ID: "c1", Options: []byte(`{"challenge":"abc"}`)}, f.err
}

func (f *fakePasskeys) FinishPasskeyLogin(
	_ context.Context, site domain.PasskeySite, ceremonyID string, response []byte, current string,
) (IssuedSession, error) {
	f.site, f.ceremonyID, f.response, f.current = site, ceremonyID, string(response), current
	return IssuedSession{Token: "issued", ExpiresAt: time.Now().Add(time.Hour)}, f.err
}

func (f *fakePasskeys) BeginPasskeyRegistration(_ context.Context, registration PasskeyRegistration) (PasskeyCeremony, error) {
	f.registration = registration
	return PasskeyCeremony{ID: "c1", Options: []byte(`{"challenge":"abc"}`)}, f.err
}

func (f *fakePasskeys) FinishPasskeyRegistration(
	_ context.Context, site domain.PasskeySite, session, ceremonyID string, response []byte,
) (domain.Passkey, error) {
	f.site, f.current, f.ceremonyID, f.response = site, session, ceremonyID, string(response)
	return domain.Passkey{ID: 3, Name: "Phone", Domain: site.Domain, CreatedAt: time.Unix(0, 0)}, f.err
}

func (f *fakePasskeys) ListPasskeys(context.Context) ([]domain.Passkey, error) {
	return []domain.Passkey{{ID: 3, Name: "Phone", Domain: "vv.example.com", CreatedAt: time.Unix(0, 0)}}, f.err
}

func (f *fakePasskeys) DeletePasskey(_ context.Context, id int64) error {
	f.deleted = id
	return f.err
}

func newPasskeyEnv(t *testing.T) (*authEnv, *fakePasskeys) {
	t.Helper()
	fake := &fakePasskeys{}
	return newAuthEnvWith(t, t.TempDir(), func(*store.DB) Options { return Options{Passkeys: fake} }), fake
}

const (
	passkeyBase    = "https://vv.example.com"
	passkeyAnswer  = `{"ceremonyId":"c1","credential":{"id":"x"},"next":"/tags"}`
	passkeyCreated = `{"ceremonyId":"c1","credential":{"id":"x"}}`
)

var passkeyTestSite = domain.PasskeySite{Domain: "vv.example.com", Origin: passkeyBase}

func TestPasskeyLogin(t *testing.T) {
	env, fake := newPasskeyEnv(t)
	env.setup()
	previous := env.login(true)
	begun := env.serve(authRequest{method: http.MethodPost, target: passkeyBase + "/api/auth/passkey/options", https: true})
	if begun.Code != http.StatusOK || !strings.Contains(begun.Body.String(), `"ceremonyId":"c1"`) ||
		!strings.Contains(begun.Body.String(), `"options":{"challenge":"abc"}`) || fake.site != passkeyTestSite {
		t.Fatalf("開始: status = %d: %s, site = %+v", begun.Code, begun.Body, fake.site)
	}
	rec := env.serve(authRequest{
		method: http.MethodPost, target: passkeyBase + "/api/auth/passkey", body: passkeyAnswer, https: true,
		cookies: []*http.Cookie{previous},
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"redirectTo":"/tags"`) {
		t.Fatalf("ログイン: status = %d: %s", rec.Code, rec.Body)
	}
	if got := responseCookie(t, rec, sessionCookieHTTPS).Value; got != "issued" {
		t.Errorf("Cookie = %q", got)
	}
	if fake.ceremonyID != "c1" || fake.response != `{"id":"x"}` || fake.current != previous.Value {
		t.Errorf("渡した値 = %+v", fake)
	}
}

func TestPasskeyLoginRejectedKeepsCookie(t *testing.T) {
	env, fake := newPasskeyEnv(t)
	env.setup()
	fake.err = domain.ErrPasskeyRejected
	rec := env.serve(authRequest{method: http.MethodPost, target: passkeyBase + "/api/auth/passkey", body: passkeyAnswer, https: true})
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "invalid_credentials") ||
		len(rec.Result().Cookies()) != 0 {
		t.Errorf("status = %d: %s, cookies = %v", rec.Code, rec.Body, rec.Result().Cookies())
	}
}

func TestPasskeysAreRefusedWhereBrowsersRefuseThem(t *testing.T) {
	env, fake := newPasskeyEnv(t)
	env.setup()
	rec := env.serve(authRequest{method: http.MethodPost, target: "http://192.168.1.20:8080/api/auth/passkey/options"})
	if rec.Code != http.StatusBadRequest || fake.site != (domain.PasskeySite{}) {
		t.Errorf("開始: status = %d, site = %+v", rec.Code, fake.site)
	}
	available := env.get("http://192.168.1.20:8080/api/auth/passkey")
	if available.Code != http.StatusOK || !strings.Contains(available.Body.String(), `"available":false`) {
		t.Errorf("可否: status = %d: %s", available.Code, available.Body)
	}
}

func TestPasskeyRegistration(t *testing.T) {
	env, fake := newPasskeyEnv(t)
	env.setup()
	cookie := env.login(true)
	post := func(target, body string) int {
		t.Helper()
		return env.serve(authRequest{
			method: http.MethodPost, target: passkeyBase + target, body: body, https: true, cookies: []*http.Cookie{cookie},
			remote: "192.0.2.9:1234",
		}).Code
	}
	const options = `{"name":"Phone","currentPassword":"secret"}`
	if code := post("/api/passkeys/options", options); code != http.StatusOK {
		t.Fatalf("開始: status = %d", code)
	}
	got := fake.registration
	if got.Site != passkeyTestSite || got.SessionToken != cookie.Value || got.Name != "Phone" ||
		got.CurrentPassword != "secret" || got.Source.String() != "192.0.2.9" {
		t.Errorf("渡した値 = %+v", got)
	}
	if code := post("/api/passkeys", passkeyCreated); code != http.StatusCreated || fake.current != cookie.Value ||
		fake.ceremonyID != "c1" || fake.response != `{"id":"x"}` {
		t.Errorf("完了: status = %d, 渡した値 = %+v", code, fake)
	}
	for _, tc := range []struct {
		err          error
		target, body string
		want         int
	}{
		{domain.ErrInvalidPasskeyName, "/api/passkeys/options", options, http.StatusBadRequest},
		{domain.ErrInvalidCredentials, "/api/passkeys/options", options, http.StatusForbidden},
		{domain.ErrLoginThrottled, "/api/passkeys/options", options, http.StatusTooManyRequests},
		{domain.ErrPasskeyRejected, "/api/passkeys", passkeyCreated, http.StatusBadRequest},
		{domain.ErrSessionNotValid, "/api/passkeys", passkeyCreated, http.StatusUnauthorized},
	} {
		fake.err = tc.err
		if code := post(tc.target, tc.body); code != tc.want {
			t.Errorf("%v: status = %d, want %d", tc.err, code, tc.want)
		}
	}
}

func TestPasskeyListAndDelete(t *testing.T) {
	env, fake := newPasskeyEnv(t)
	cookie := env.setup()
	list := env.get("/api/passkeys", cookie)
	const want = `{"items":[{"createdAt":"1970-01-01T00:00:00Z","domain":"vv.example.com","id":3,"lastUsedAt":null,"name":"Phone"}]}`
	if list.Code != http.StatusOK || strings.TrimSpace(list.Body.String()) != want {
		t.Errorf("一覧: status = %d: %s", list.Code, list.Body)
	}
	rec := env.serve(authRequest{method: http.MethodDelete, target: "/api/passkeys/3", cookies: []*http.Cookie{cookie}})
	if rec.Code != http.StatusNoContent || fake.deleted != 3 {
		t.Errorf("削除: status = %d, id = %d", rec.Code, fake.deleted)
	}
}
