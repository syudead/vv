package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strconv"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// Passkeys registers passkeys and signs in with them; a refused response or ceremony matches ErrPasskeyRejected.
type Passkeys interface {
	PasskeyLoginAvailable(ctx context.Context, site domain.PasskeySite) (bool, error)
	BeginPasskeyLogin(ctx context.Context, site domain.PasskeySite) (PasskeyCeremony, error)
	FinishPasskeyLogin(ctx context.Context, site domain.PasskeySite, ceremonyID string, response []byte, currentToken string) (IssuedSession, error)
	// BeginPasskeyRegistration matches ErrInvalidCredentials for a wrong current password and ErrLoginThrottled.
	BeginPasskeyRegistration(ctx context.Context, registration PasskeyRegistration) (PasskeyCeremony, error)
	// FinishPasskeyRegistration matches ErrSessionNotValid when the session was revoked meanwhile.
	FinishPasskeyRegistration(ctx context.Context, site domain.PasskeySite, sessionToken, ceremonyID string, response []byte) (domain.Passkey, error)
	ListPasskeys(ctx context.Context) ([]domain.Passkey, error)
	// Deleting an absent ID is a no-op.
	DeletePasskey(ctx context.Context, id int64) error
}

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
	// Source is zero when the remote IP cannot be parsed.
	Source netip.Addr
}

var errPasskeysNotConfigured = errors.New("passkeys are not configured")

// passkeySite trusts Host: a foreign one names a domain no stored passkey belongs to, and the browser signs the real
// origin into every response.
func (s *server) passkeySite(r *http.Request) (domain.PasskeySite, error) {
	return domain.NewPasskeySite(s.clientOrigin(r).https, r.Host)
}

// passkeysHere writes the error when passkeys cannot be used at the request's address.
func (s *server) passkeysHere(w http.ResponseWriter, r *http.Request) (domain.PasskeySite, bool) {
	if s.passkeys == nil {
		s.internalError(w, "Cannot use passkeys.", errPasskeysNotConfigured)
		return domain.PasskeySite{}, false
	}
	site, err := s.passkeySite(r)
	if err != nil {
		s.invalidRequest(w, "Passkeys need HTTPS with a domain name, or localhost.")
		return domain.PasskeySite{}, false
	}
	return site, true
}

func (s *server) GetPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	if s.passkeys == nil {
		s.internalError(w, "Cannot use passkeys.", errPasskeysNotConfigured)
		return
	}
	available := false
	if site, err := s.passkeySite(r); err == nil {
		available, err = s.passkeys.PasskeyLoginAvailable(r.Context(), site)
		if err != nil {
			s.internalError(w, "Could not check passkey sign-in.", err)
			return
		}
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, gen.PasskeyLogin{Available: available}, s.logger)
}

func (s *server) BeginPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	site, ok := s.passkeysHere(w, r)
	if !ok {
		return
	}
	ceremony, err := s.passkeys.BeginPasskeyLogin(r.Context(), site)
	if err != nil {
		s.internalError(w, "Could not begin the passkey sign-in.", err)
		return
	}
	s.writePasskeyCeremony(w, ceremony)
}

func (s *server) FinishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	site, ok := s.passkeysHere(w, r)
	if !ok {
		return
	}
	var body gen.PasskeyLoginRequest
	if !s.readJSONBody(w, r, &body) {
		return
	}
	response, ok := s.passkeyResponse(w, body.Credential)
	if !ok {
		return
	}
	current := s.sessionToken(r)
	session, err := s.passkeys.FinishPasskeyLogin(r.Context(), site, body.CeremonyId, response, current)
	if errors.Is(err, domain.ErrPasskeyRejected) {
		s.logAuthEvent(r, "passkey_login_failed")
		s.writeError(w, http.StatusUnauthorized, gen.ErrorCodeInvalidCredentials, "The passkey was not accepted.")
		return
	}
	if err != nil {
		s.internalError(w, "Could not sign in.", err)
		return
	}
	s.signedIn(w, r, session, current, "passkey_login", body.Next)
}

func (s *server) BeginPasskeyRegistration(w http.ResponseWriter, r *http.Request) {
	site, ok := s.passkeysHere(w, r)
	if !ok {
		return
	}
	var body gen.PasskeyOptionsRequest
	if !s.readAuthBody(w, r, &body) {
		return
	}
	ceremony, err := s.passkeys.BeginPasskeyRegistration(r.Context(), PasskeyRegistration{
		Site:            site,
		SessionToken:    s.sessionToken(r),
		Name:            body.Name,
		CurrentPassword: body.CurrentPassword,
		Source:          s.clientOrigin(r).source,
	})
	switch {
	case err == nil:
		s.writePasskeyCeremony(w, ceremony)
	case errors.Is(err, domain.ErrInvalidPasskeyName):
		s.invalidRequest(w, "Passkey names must be 1 to "+strconv.Itoa(domain.PasskeyNameMaxLength)+
			" characters, with no control characters.")
	case errors.Is(err, domain.ErrInvalidCredentials):
		s.logAuthEvent(r, "passkey_add_failed")
		s.writeError(w, http.StatusForbidden, gen.ErrorCodeInvalidCredentials, "The current password is incorrect.")
	case errors.Is(err, domain.ErrLoginThrottled):
		s.loginThrottled(w, r, err, "passkey_add_throttled")
	default:
		s.internalError(w, "Could not begin adding the passkey.", err)
	}
}

func (s *server) FinishPasskeyRegistration(w http.ResponseWriter, r *http.Request) {
	site, ok := s.passkeysHere(w, r)
	if !ok {
		return
	}
	var body gen.PasskeyRegistrationRequest
	if !s.readJSONBody(w, r, &body) {
		return
	}
	response, ok := s.passkeyResponse(w, body.Credential)
	if !ok {
		return
	}
	passkey, err := s.passkeys.FinishPasskeyRegistration(r.Context(), site, s.sessionToken(r), body.CeremonyId, response)
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrPasskeyRejected):
		s.invalidRequest(w, "The passkey could not be verified. Start again.")
		return
	case errors.Is(err, domain.ErrSessionNotValid):
		s.unauthenticated(w)
		return
	default:
		s.internalError(w, "Could not add the passkey.", err)
		return
	}
	s.logAuthEvent(r, "passkey_added")
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusCreated, toAPIPasskey(passkey), s.logger)
}

func (s *server) ListPasskeys(w http.ResponseWriter, r *http.Request) {
	if s.passkeys == nil {
		s.internalError(w, "Cannot load the passkeys.", errPasskeysNotConfigured)
		return
	}
	passkeys, err := s.passkeys.ListPasskeys(r.Context())
	if err != nil {
		s.internalError(w, "Could not load the passkeys.", err)
		return
	}
	items := make([]gen.Passkey, 0, len(passkeys))
	for _, passkey := range passkeys {
		items = append(items, toAPIPasskey(passkey))
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, gen.PasskeyList{Items: items}, s.logger)
}

func (s *server) DeletePasskey(w http.ResponseWriter, r *http.Request, id gen.PasskeyId) {
	if s.passkeys == nil {
		s.internalError(w, "Cannot delete the passkey.", errPasskeysNotConfigured)
		return
	}
	if err := s.passkeys.DeletePasskey(r.Context(), id); err != nil {
		s.internalError(w, "Could not delete the passkey.", err)
		return
	}
	s.logAuthEvent(r, "passkey_deleted")
	w.Header().Set("Cache-Control", cacheNoStore)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) writePasskeyCeremony(w http.ResponseWriter, ceremony PasskeyCeremony) {
	var options map[string]any
	if err := json.Unmarshal(ceremony.Options, &options); err != nil {
		s.internalError(w, "Could not prepare the passkey.", err)
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, gen.PasskeyCeremony{CeremonyId: ceremony.ID, Options: options}, s.logger)
}

// passkeyResponse re-encodes the browser's response, which only the verifier interprets.
func (s *server) passkeyResponse(w http.ResponseWriter, credential map[string]any) ([]byte, bool) {
	response, err := json.Marshal(credential)
	if err != nil {
		s.internalError(w, "Could not read the passkey.", err)
		return nil, false
	}
	return response, true
}

func toAPIPasskey(passkey domain.Passkey) gen.Passkey {
	out := gen.Passkey{
		Id: passkey.ID, Name: passkey.Name, Domain: passkey.Domain, CreatedAt: passkey.CreatedAt.UTC(),
	}
	if !passkey.LastUsedAt.IsZero() {
		lastUsed := passkey.LastUsedAt.UTC()
		out.LastUsedAt = &lastUsed
	}
	return out
}
