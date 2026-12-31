package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

const (
	peerScheme         = "VV-Peer"
	peerAudienceHeader = "X-VV-Peer-Audience"
	maxPeerBodyBytes   = 8 << 10
)

// Pairing is app.Pairing: the pairing code, the outgoing links this node reads with their states, and the
// incoming grant of the node that reads this one.
type Pairing interface {
	State(ctx context.Context) (domain.PeerState, error)
	// IssueCode answers domain.ErrAlreadyPaired on a node another VVMDM reads.
	IssueCode(ctx context.Context) (domain.PairingCode, error)
	// Pair answers domain.ErrPeerLimit for a ninth link and domain.ErrAlreadyPaired for a node already read.
	Pair(ctx context.Context, input domain.PairInput) (domain.PeerState, error)
	// ChangeAddress answers domain.ErrNotFound without the link of nodeID.
	ChangeAddress(ctx context.Context, nodeID, address string) (domain.PeerState, error)
	// ConfirmCertificate answers domain.ErrFingerprintChanged unless fingerprint is the one the link of nodeID
	// waits on, and domain.ErrNotFound without that link.
	ConfirmCertificate(ctx context.Context, nodeID, fingerprint string) (domain.PeerState, error)
	// Unpair removes the link of nodeID; RevokeGrant removes the grant. Each does nothing without one.
	Unpair(ctx context.Context, nodeID string) error
	RevokeGrant(ctx context.Context) error
	Accept(ctx context.Context, req domain.PairingRequest) (domain.PairingAnswer, error)
	// Handshake answers domain.ErrPeerUnknown for a secret that is not the grant's credential.
	Handshake(ctx context.Context, secret string) (domain.PeerNode, error)
	Forget(ctx context.Context, nodeID string) error
	// Authenticate reports whether secret is the grant's credential.
	Authenticate(ctx context.Context, secret string) (bool, error)
	// LinkFolders answers the snapshot of the link's media folders with its state, or domain.ErrNotFound
	// without the link of nodeID.
	LinkFolders(ctx context.Context, nodeID string) (domain.PeerLinkFolders, error)
	// SetLinkFolderEnabled switches a snapshot row on this node only; domain.ErrNotFound without it.
	SetLinkFolderEnabled(ctx context.Context, nodeID string, folderID int64, enabled bool) (domain.PeerMediaFolder, error)
}

type peerRequestKey struct{}

// peerLedgerKey tracks every peer-credential request under one key, since a node has at most one grant;
// the colon namespace cannot collide with base64url session IDs.
const peerLedgerKey = "peer:"

// isPeerRequest reports a request the auth boundary accepted with the peer credential.
func isPeerRequest(ctx context.Context) bool {
	return peerRequestFrom(ctx) != nil
}

func peerRequestFrom(ctx context.Context) *trackedRequest {
	tracked, _ := ctx.Value(peerRequestKey{}).(*trackedRequest)
	return tracked
}

// revokePeerRequests cancels the in-flight peer-credential requests after the record is deleted,
// except the request asking for the deletion, which still has to answer.
func (s *server) revokePeerRequests(ctx context.Context) {
	s.sessions.revokeExcept(peerLedgerKey, peerRequestFrom(ctx))
}

// peerSecret reads one Authorization header with the VV-Peer scheme; present is true whenever that
// scheme is used, so a malformed value is refused rather than treated as a cookie request.
func peerSecret(r *http.Request) (secret string, present bool) {
	values := r.Header.Values("Authorization")
	for _, value := range values {
		scheme, rest, _ := strings.Cut(value, " ")
		if strings.EqualFold(scheme, peerScheme) {
			present = true
			secret = rest
		}
	}
	if len(values) != 1 || secret == "" || strings.ContainsAny(secret, " \t") {
		return "", present
	}
	return secret, present
}

// peerBoundary classifies a request carrying the peer credential: no cookie and, through the context
// value, no same-origin check. Like an API token it registers before validating, so unpairing cancels it.
func (s *server) peerBoundary(
	w http.ResponseWriter, r *http.Request, next http.Handler, class access, secret string,
	setAudience func(domain.Audience),
) {
	setAudience(domain.AudienceGuest)
	if s.pairing == nil || secret == "" {
		s.peerUnknown(w)
		return
	}
	check := func(ctx context.Context) (bool, error) { return s.pairing.Authenticate(ctx, secret) }
	ctx, tracked, release := s.sessions.openWith(r.Context(), w, peerLedgerKey, check)
	defer release()
	valid, err := check(ctx)
	if tracked.revoked() {
		valid, err = false, nil
	}
	if err != nil {
		s.internalError(w, "Could not check the peer credential.", err)
		return
	}
	if valid {
		ctx, valid = s.sessions.serve(ctx, tracked, time.Time{})
	}
	if !valid {
		s.peerUnknown(w)
		return
	}
	audience := domain.AudienceOwner
	switch values := r.Header.Values(peerAudienceHeader); {
	case len(values) == 0:
	case len(values) == 1 && values[0] == domain.AudienceGuest.String():
		audience = domain.AudienceGuest
	default:
		s.invalidRequest(w, "X-VV-Peer-Audience must be guest when present.")
		return
	}
	// The reader's switches replace this node's own, which never apply to a peer request.
	excluded, ok := peerExcludedFolders(r)
	if !ok {
		s.invalidRequest(w, "X-VV-Peer-Excluded-Folders must be comma-separated positive ids when present.")
		return
	}
	audience = audience.WithExcludedFolders(excluded)
	if !peerAllowed(r) {
		s.writeReasonError(w, http.StatusForbidden, codeForbidden, gen.ErrorReasonPeerNotAllowed,
			"The paired VVMDM cannot use this operation.")
		return
	}
	if !audience.IsOwner() && class != accessGuest {
		s.unauthenticated(w)
		return
	}
	setAudience(audience)
	if class == accessBearer {
		// The reader forwards what its own API token asked for.
		ctx = domain.WithActivitySource(ctx, domain.ActivitySourceAPI)
	}
	ctx = context.WithValue(withAudience(ctx, audience), peerRequestKey{}, tracked)
	next.ServeHTTP(w, r.WithContext(ctx))
}

func (s *server) peerUnknown(w http.ResponseWriter) {
	s.writeReasonError(w, http.StatusUnauthorized, gen.ErrorCodeUnauthenticated, gen.ErrorReasonPeerUnknown,
		"The paired VVMDM credential is not known here.")
}

func (s *server) requirePairing(w http.ResponseWriter) bool {
	if s.pairing == nil {
		s.internalError(w, "Pairing is not available.", errors.New("pairing is not configured"))
		return false
	}
	return true
}

func (s *server) GetPeer(w http.ResponseWriter, r *http.Request) {
	if !s.requirePairing(w) {
		return
	}
	state, err := s.pairing.State(r.Context())
	if err != nil {
		s.internalError(w, "Could not read the pairing.", err)
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, peerStateBody(state, audienceFrom(r.Context())), s.logger)
}

// peerStateBody gives guests each link's slot, state and reason only.
func peerStateBody(state domain.PeerState, audience domain.Audience) gen.PeerState {
	owner := audience.IsOwner()
	body := gen.PeerState{Links: make([]gen.PeerLinkState, len(state.Links))}
	for i, link := range state.Links {
		body.Links[i] = peerLinkBody(link, owner)
	}
	if !owner {
		return body
	}
	node := peerNodeBody(state.Node)
	body.Node = &node
	if state.Grant != nil {
		body.Grant = &gen.PeerGrant{Name: state.Grant.Name, PairedAt: state.Grant.PairedAt}
	}
	return body
}

func peerLinkBody(link domain.PeerLinkState, owner bool) gen.PeerLinkState {
	body := gen.PeerLinkState{Slot: link.Link.Slot, State: gen.PeerLinkStateState(link.State)}
	if link.Reason != "" {
		reason := gen.PeerLinkStateReason(link.Reason)
		body.Reason = &reason
	}
	if !owner {
		return body
	}
	pinned := link.Link.PinnedSPKI != ""
	body.NodeId, body.Name, body.Address, body.Pinned = &link.Link.NodeID, &link.Link.Name, &link.Link.Address, &pinned
	if link.PeerVersion != "" {
		body.Version = &link.PeerVersion
	}
	if link.Fingerprint != "" {
		body.Fingerprint = &link.Fingerprint
	}
	return body
}

func peerNodeBody(node domain.PeerNode) gen.PeerNode {
	return gen.PeerNode{Id: node.ID, Name: node.Name, Version: node.Version}
}

// UnpairPeer removes the link of nodeID; the grant's credential stays valid, so no peer request is canceled.
func (s *server) UnpairPeer(w http.ResponseWriter, r *http.Request, nodeID string) {
	if !s.requirePairing(w) {
		return
	}
	if err := s.pairing.Unpair(r.Context(), nodeID); err != nil {
		s.internalError(w, "Could not unpair.", err)
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) RevokePeerGrant(w http.ResponseWriter, r *http.Request) {
	if !s.requirePairing(w) {
		return
	}
	s.dropGrant(w, r, s.pairing.RevokeGrant)
}

// dropGrant deletes the grant through drop and cancels the reading node's requests in flight.
func (s *server) dropGrant(w http.ResponseWriter, r *http.Request, drop func(context.Context) error) {
	if err := drop(r.Context()); err != nil {
		s.internalError(w, "Could not revoke the access.", err)
		return
	}
	s.revokePeerRequests(r.Context())
	w.Header().Set("Cache-Control", cacheNoStore)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) IssuePairingCode(w http.ResponseWriter, r *http.Request) {
	if !s.requirePairing(w) {
		return
	}
	code, err := s.pairing.IssueCode(r.Context())
	if err != nil {
		s.writePairingError(w, err, "Could not issue a pairing code.")
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusCreated, gen.PairingCode{Code: code.Value, ExpiresAt: code.ExpiresAt}, s.logger)
}

func (s *server) PairPeer(w http.ResponseWriter, r *http.Request) {
	if !s.requirePairing(w) {
		return
	}
	var body gen.PairPeerRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxPeerBodyBytes)
	if !s.readJSONBody(w, r, &body) {
		return
	}
	input := domain.PairInput{Address: body.Address, Code: body.Code, Fingerprint: valueOrZero(body.Fingerprint)}
	state, err := s.pairing.Pair(r.Context(), input)
	if err != nil {
		s.writePairingError(w, err, "Could not pair.")
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusCreated, peerStateBody(state, domain.AudienceOwner), s.logger)
}

func (s *server) UpdatePeerAddress(w http.ResponseWriter, r *http.Request, nodeID string) {
	if !s.requirePairing(w) {
		return
	}
	var body gen.UpdatePeerAddressRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxPeerBodyBytes)
	if !s.readJSONBody(w, r, &body) {
		return
	}
	state, err := s.pairing.ChangeAddress(r.Context(), nodeID, body.Address)
	if errors.Is(err, domain.ErrNotFound) {
		s.notFound(w, "This VVMDM does not read that one.")
		return
	}
	if err != nil {
		s.writePairingError(w, err, "Could not change the address.")
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, peerStateBody(state, domain.AudienceOwner), s.logger)
}

func (s *server) ConfirmPeerCertificate(w http.ResponseWriter, r *http.Request, nodeID string) {
	if !s.requirePairing(w) {
		return
	}
	var body gen.PeerCertificateRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxPeerBodyBytes)
	if !s.readJSONBody(w, r, &body) {
		return
	}
	state, err := s.pairing.ConfirmCertificate(r.Context(), nodeID, body.Fingerprint)
	switch {
	case errors.Is(err, domain.ErrFingerprintChanged):
		s.fingerprintChanged(w, r, nodeID)
		return
	case errors.Is(err, domain.ErrNotFound):
		s.notFound(w, "This VVMDM does not read that one.")
		return
	case err != nil:
		s.internalError(w, "Could not trust the certificate.", err)
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, peerStateBody(state, domain.AudienceOwner), s.logger)
}

// fingerprintChanged names the fingerprint the link of nodeID now waits on, so the page can show it in place of
// the old one.
func (s *server) fingerprintChanged(w http.ResponseWriter, r *http.Request, nodeID string) {
	body := gen.Error{
		Code: codeConflict, Reason: reasonRef(gen.ErrorReasonFingerprintChanged),
		Message: "The certificate of the other VVMDM changed again.",
	}
	if state, err := s.pairing.State(r.Context()); err == nil {
		for _, link := range state.Links {
			if link.Link.NodeID == nodeID && link.Fingerprint != "" {
				body.Fingerprint = &link.Fingerprint
			}
		}
	}
	s.writeErrorBody(w, http.StatusConflict, body)
}

func (s *server) AcceptPairing(w http.ResponseWriter, r *http.Request) {
	if !s.requirePairing(w) {
		return
	}
	var body gen.PairingRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxPeerBodyBytes)
	if !s.readJSONBody(w, r, &body) {
		return
	}
	answer, err := s.pairing.Accept(r.Context(), domain.PairingRequest{
		Code: body.Code,
		Node: domain.PeerNode{ID: body.Node.Id, Name: body.Node.Name, Version: body.Node.Version},
	})
	if err != nil {
		s.writePairingError(w, err, "Could not accept the pairing.")
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusCreated, gen.PairingAnswer{Node: peerNodeBody(answer.Node), Secret: answer.Secret}, s.logger)
}

// PeerHandshake is public at the boundary so the reading node can tell an unknown credential from a
// refused operation; the handler checks the secret itself.
func (s *server) PeerHandshake(w http.ResponseWriter, r *http.Request) {
	if !s.requirePairing(w) {
		return
	}
	secret, _ := peerSecret(r)
	if secret == "" {
		s.peerUnknown(w)
		return
	}
	node, err := s.pairing.Handshake(r.Context(), secret)
	if errors.Is(err, domain.ErrPeerUnknown) {
		s.peerUnknown(w)
		return
	}
	if err != nil {
		s.internalError(w, "Could not answer the handshake.", err)
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, gen.PeerHandshake{Node: peerNodeBody(node)}, s.logger)
}

// ForgetPeer drops the grant of the reading node that asks, after it removed its link.
func (s *server) ForgetPeer(w http.ResponseWriter, r *http.Request, nodeID string) {
	if !s.requirePairing(w) {
		return
	}
	s.dropGrant(w, r, func(ctx context.Context) error { return s.pairing.Forget(ctx, nodeID) })
}

func reasonRef(reason gen.ErrorReason) *gen.ErrorReason { return &reason }

func (s *server) writePairingError(w http.ResponseWriter, err error, fallback string) {
	var (
		address     *domain.InvalidPeerAddressError
		untrusted   *domain.CertificateUntrustedError
		unreachable *domain.PeerUnreachableError
	)
	switch {
	case errors.As(err, &address):
		s.writeErrorBody(w, http.StatusBadRequest, gen.Error{
			Code: codeInvalidRequest, Reason: reasonRef(gen.ErrorReasonInvalidAddress), Field: &address.Field,
			Message: "Enter an address starting with http:// or https://, with a host and no path.",
		})
	case errors.Is(err, domain.ErrInvalidPairingCode):
		s.invalidRequestReason(w, gen.ErrorReasonInvalidCode, "The pairing code is unknown, used or expired.")
	case errors.Is(err, domain.ErrInvalidPairingInput):
		s.invalidRequest(w, "The pairing request has invalid values.")
	case errors.Is(err, domain.ErrAlreadyPaired):
		s.conflictReason(w, gen.ErrorReasonAlreadyPaired, "This VVMDM already reads that one, or the other VVMDM is already read by one.")
	case errors.Is(err, domain.ErrPeerLimit):
		s.conflictReason(w, gen.ErrorReasonPeerLimit, "This VVMDM already reads the most VVMDMs it can.")
	case errors.As(err, &untrusted):
		s.writeErrorBody(w, http.StatusConflict, gen.Error{
			Code: codeConflict, Reason: reasonRef(gen.ErrorReasonCertificateUntrusted), Fingerprint: &untrusted.Fingerprint,
			Message: "The certificate of the other VVMDM is not trusted.",
		})
	case errors.As(err, &unreachable):
		s.logger.Info("pairing failed", slog.Any("error", err))
		s.conflictReason(w, gen.ErrorReasonPeerUnreachable, unreachable.Message)
	default:
		s.internalError(w, fallback, err)
	}
}
