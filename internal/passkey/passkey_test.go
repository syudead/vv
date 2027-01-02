package passkey

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"

	"github.com/syudead/vv/internal/domain"
)

const (
	flagUserPresent  = 0x01
	flagUserVerified = 0x04
	flagAttested     = 0x40
)

var site = domain.PasskeySite{Domain: "vv.example.com", Origin: "https://vv.example.com"}

func b64(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

// authenticator signs as a browser and its security key would, for the origin it believes it is at.
type authenticator struct {
	t      *testing.T
	key    *ecdsa.PrivateKey
	id     []byte
	handle string
	origin string
	flags  byte
	count  uint32
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &authenticator{
		t: t, key: key, id: []byte("credential-0001"), origin: site.Origin,
		flags: flagUserPresent | flagUserVerified, count: 1,
	}
}

func (a *authenticator) clientData(ceremony string, options []byte) []byte {
	a.t.Helper()
	var parsed struct {
		Challenge string `json:"challenge"`
		User      struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(options, &parsed); err != nil {
		a.t.Fatal(err)
	}
	if parsed.User.ID != "" {
		a.handle = parsed.User.ID
	}
	return a.json(map[string]any{"type": ceremony, "challenge": parsed.Challenge, "origin": a.origin, "crossOrigin": false})
}

func (a *authenticator) json(value any) []byte {
	a.t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		a.t.Fatal(err)
	}
	return raw
}

func (a *authenticator) cbor(value any) []byte {
	a.t.Helper()
	raw, err := webauthncbor.Marshal(value)
	if err != nil {
		a.t.Fatal(err)
	}
	return raw
}

func (a *authenticator) data(flags byte) []byte {
	hash := sha256.Sum256([]byte(site.Domain))
	return binary.BigEndian.AppendUint32(append(hash[:], flags), a.count)
}

func (a *authenticator) response(body map[string]any) []byte {
	return a.json(map[string]any{
		"id": b64(a.id), "rawId": b64(a.id), "type": "public-key",
		"clientExtensionResults": map[string]any{}, "response": body,
	})
}

func (a *authenticator) create(options []byte) []byte {
	a.t.Helper()
	client := a.clientData("webauthn.create", options)
	point, err := a.key.PublicKey.Bytes()
	if err != nil {
		a.t.Fatal(err)
	}
	publicKey := a.cbor(map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})
	data := append(a.data(a.flags|flagAttested), make([]byte, 16)...)
	data = binary.BigEndian.AppendUint16(data, uint16(len(a.id)))
	data = append(append(data, a.id...), publicKey...)
	return a.response(map[string]any{
		"clientDataJSON":    b64(client),
		"attestationObject": b64(a.cbor(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data})),
	})
}

func (a *authenticator) get(options []byte) []byte {
	a.t.Helper()
	client := a.clientData("webauthn.get", options)
	data := a.data(a.flags)
	clientHash := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, data...), clientHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		a.t.Fatal(err)
	}
	return a.response(map[string]any{
		"clientDataJSON": b64(client), "authenticatorData": b64(data), "signature": b64(signature), "userHandle": a.handle,
	})
}

func register(t *testing.T, a *authenticator) (domain.Passkey, error) {
	t.Helper()
	options, state, err := Verifier{}.BeginRegistration(site, "owner", []byte("handle"), nil)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := Verifier{}.FinishRegistration(site, state, a.create(options))
	return domain.Passkey{ID: 7, Credential: credential}, err
}

func signIn(t *testing.T, a *authenticator, registered ...domain.Passkey) (domain.Passkey, error) {
	t.Helper()
	options, state, err := Verifier{}.BeginLogin(site)
	if err != nil {
		t.Fatal(err)
	}
	return Verifier{}.FinishLogin(site, state, a.get(options), registered)
}

func TestRegisteredPasskeySignsIn(t *testing.T) {
	a := newAuthenticator(t)
	registered, err := register(t, a)
	if err != nil {
		t.Fatalf("FinishRegistration: %v", err)
	}
	if string(registered.Credential.UserHandle) != "handle" || string(registered.Credential.ID) != string(a.id) {
		t.Errorf("credential = %+v", registered.Credential)
	}
	a.count = 5
	used, err := signIn(t, a, registered)
	if err != nil {
		t.Fatalf("FinishLogin: %v", err)
	}
	if used.ID != registered.ID || used.Credential.SignCount != 5 {
		t.Errorf("used = %+v", used)
	}
}

func TestRegistrationOptions(t *testing.T) {
	registered := domain.Passkey{Credential: domain.PasskeyCredential{ID: []byte("old")}}
	options, _, err := Verifier{}.BeginRegistration(site, "owner", []byte("handle"), []domain.Passkey{registered})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		RP                     struct{ ID string }
		ExcludeCredentials     []struct{ ID string }
		AuthenticatorSelection struct{ ResidentKey, UserVerification string }
	}
	if err := json.Unmarshal(options, &got); err != nil {
		t.Fatal(err)
	}
	if got.RP.ID != site.Domain || len(got.ExcludeCredentials) != 1 || got.ExcludeCredentials[0].ID != b64([]byte("old")) ||
		got.AuthenticatorSelection.ResidentKey != "required" || got.AuthenticatorSelection.UserVerification != "required" {
		t.Errorf("options = %s", options)
	}
}

func TestRegistrationRejectsAnotherOrigin(t *testing.T) {
	a := newAuthenticator(t)
	a.origin = "https://evil.example.com"
	if _, err := register(t, a); !errors.Is(err, domain.ErrPasskeyRejected) {
		t.Errorf("err = %v, want ErrPasskeyRejected", err)
	}
}

func TestLoginRejects(t *testing.T) {
	for name, tamper := range map[string]func(*testing.T, *authenticator, *domain.Passkey){
		"別のオリジン": func(_ *testing.T, a *authenticator, _ *domain.Passkey) { a.origin = "https://evil.example.com" },
		"本人確認なし": func(_ *testing.T, a *authenticator, _ *domain.Passkey) { a.flags = flagUserPresent },
		"進まない回数": func(_ *testing.T, a *authenticator, _ *domain.Passkey) { a.count = 1 },
		"別の鍵":    func(t *testing.T, a *authenticator, _ *domain.Passkey) { t.Helper(); a.key = newAuthenticator(t).key },
		"消した鍵":   func(_ *testing.T, _ *authenticator, p *domain.Passkey) { p.Credential.ID = []byte("other") },
	} {
		t.Run(name, func(t *testing.T) {
			a := newAuthenticator(t)
			registered, err := register(t, a)
			if err != nil {
				t.Fatal(err)
			}
			a.count = 2
			tamper(t, a, &registered)
			if _, err := signIn(t, a, registered); !errors.Is(err, domain.ErrPasskeyRejected) {
				t.Errorf("err = %v, want ErrPasskeyRejected", err)
			}
		})
	}
}
