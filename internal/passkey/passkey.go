// Package passkey runs the WebAuthn ceremonies that register and verify passkeys.
package passkey

import (
	"encoding/json"
	"fmt"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/syudead/vv/internal/domain"
)

const displayName = "VVMDM"

// Verifier is stateless; the caller keeps each ceremony's state and uses it once.
type Verifier struct{}

// owner adapts the single account to the library's user.
type owner struct {
	handle      []byte
	name        string
	credentials []webauthn.Credential
}

func (o owner) WebAuthnID() []byte                         { return o.handle }
func (o owner) WebAuthnName() string                       { return o.name }
func (o owner) WebAuthnDisplayName() string                { return o.name }
func (o owner) WebAuthnCredentials() []webauthn.Credential { return o.credentials }

// User verification is required because a passkey replaces the password rather than adding a second factor.
func relyingParty(site domain.PasskeySite) (*webauthn.WebAuthn, error) {
	rp, err := webauthn.New(&webauthn.Config{
		RPID:                  site.Domain,
		RPDisplayName:         displayName,
		RPOrigins:             []string{site.Origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("cannot prepare passkeys for %s: %w", site.Domain, err)
	}
	return rp, nil
}

// BeginRegistration returns the browser's creation options and the state FinishRegistration needs; registered
// credentials are excluded so one authenticator is not added twice.
func (Verifier) BeginRegistration(
	site domain.PasskeySite, username string, userHandle []byte, registered []domain.Passkey,
) (options, state []byte, err error) {
	rp, err := relyingParty(site)
	if err != nil {
		return nil, nil, err
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(registered))
	for _, passkey := range registered {
		exclude = append(exclude, protocol.CredentialDescriptor{
			Type: protocol.PublicKeyCredentialType, CredentialID: passkey.Credential.ID,
		})
	}
	creation, session, err := rp.BeginRegistration(
		owner{handle: userHandle, name: username}, webauthn.WithExclusions(exclude))
	if err != nil {
		return nil, nil, fmt.Errorf("cannot begin the passkey registration: %w", err)
	}
	return encode(creation.Response, session)
}

func (Verifier) FinishRegistration(
	site domain.PasskeySite, state, response []byte,
) (domain.PasskeyCredential, error) {
	rp, session, err := resume(site, state)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return domain.PasskeyCredential{}, rejected(err)
	}
	credential, err := rp.CreateCredential(owner{handle: session.UserID}, session, parsed)
	if err != nil {
		return domain.PasskeyCredential{}, rejected(err)
	}
	return domain.PasskeyCredential{
		ID:             credential.ID,
		UserHandle:     session.UserID,
		PublicKey:      credential.PublicKey,
		SignCount:      credential.Authenticator.SignCount,
		BackupEligible: credential.Flags.BackupEligible,
	}, nil
}

// BeginLogin names no credential, so the browser offers every passkey it holds for the site.
func (Verifier) BeginLogin(site domain.PasskeySite) (options, state []byte, err error) {
	rp, err := relyingParty(site)
	if err != nil {
		return nil, nil, err
	}
	assertion, session, err := rp.BeginDiscoverableLogin()
	if err != nil {
		return nil, nil, fmt.Errorf("cannot begin the passkey sign-in: %w", err)
	}
	return encode(assertion.Response, session)
}

// FinishLogin returns the registered passkey that signed the response, with its new signature count.
func (Verifier) FinishLogin(
	site domain.PasskeySite, state, response []byte, registered []domain.Passkey,
) (domain.Passkey, error) {
	rp, session, err := resume(site, state)
	if err != nil {
		return domain.Passkey{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return domain.Passkey{}, rejected(err)
	}
	var used domain.Passkey
	find := func(id, _ []byte) (webauthn.User, error) {
		for _, passkey := range registered {
			if string(passkey.Credential.ID) == string(id) {
				used = passkey
				return owner{
					handle:      passkey.Credential.UserHandle,
					credentials: []webauthn.Credential{toLibrary(passkey.Credential)},
				}, nil
			}
		}
		return nil, domain.ErrNotFound
	}
	_, credential, err := rp.ValidatePasskeyLogin(find, session, parsed)
	if err != nil {
		return domain.Passkey{}, rejected(err)
	}
	// A count that does not advance means the key was copied off its authenticator.
	if credential.Authenticator.CloneWarning {
		return domain.Passkey{}, fmt.Errorf("%w: the signature count did not advance", domain.ErrPasskeyRejected)
	}
	used.Credential.SignCount = credential.Authenticator.SignCount
	return used, nil
}

func toLibrary(credential domain.PasskeyCredential) webauthn.Credential {
	return webauthn.Credential{
		ID:            credential.ID,
		PublicKey:     credential.PublicKey,
		Flags:         webauthn.CredentialFlags{BackupEligible: credential.BackupEligible},
		Authenticator: webauthn.Authenticator{SignCount: credential.SignCount},
	}
}

func encode(options any, session *webauthn.SessionData) ([]byte, []byte, error) {
	encodedOptions, err := json.Marshal(options)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot encode the passkey options: %w", err)
	}
	state, err := json.Marshal(session)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot encode the passkey ceremony: %w", err)
	}
	return encodedOptions, state, nil
}

func resume(site domain.PasskeySite, state []byte) (*webauthn.WebAuthn, webauthn.SessionData, error) {
	var session webauthn.SessionData
	if err := json.Unmarshal(state, &session); err != nil {
		return nil, session, fmt.Errorf("cannot decode the passkey ceremony: %w", err)
	}
	rp, err := relyingParty(site)
	return rp, session, err
}

func rejected(err error) error {
	return fmt.Errorf("%w: %w", domain.ErrPasskeyRejected, err)
}
