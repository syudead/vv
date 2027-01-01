package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/extgen"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// A request naming a link's videos goes to the same operation of that link's external API
// (docs/design-docs/peer-library.md#the-external-api-reaches-a-links-videos).

// peerExternalOperations are the external operations the peer credential reaches: those naming videos.
var peerExternalOperations = []string{
	"GET " + externalAPIBase + "/videos",
	"GET " + externalAPIBase + "/videos/lookup",
	"POST " + externalAPIBase + "/video-tags",
	"POST " + externalAPIBase + "/video-display-names",
	"POST " + externalAPIBase + "/video-thumbnails",
	"POST " + externalAPIBase + "/video-images",
	"POST " + externalAPIBase + "/video-work-info",
}

// maxForwardedExternal bounds the answer of a write of 20,000 videos, which has no pages.
const maxForwardedExternal = 128 << 20

func (e *externalServer) ListPeers(w http.ResponseWriter, r *http.Request) {
	links, err := e.s.readLinks(r.Context())
	if err != nil {
		e.internalError(w, "Could not read the pairing.", err)
		return
	}
	out := extgen.PeerList{Items: make([]extgen.Peer, len(links))}
	for i, link := range links {
		out.Items[i] = extgen.Peer{
			Id: link.Link.Slot, Name: link.Link.Name, Connected: link.State == domain.PeerConnected,
		}
	}
	writeExternalBody(w, e.s, out)
}

// linkSlots are the slots of the links this request reaches.
func (e *externalServer) linkSlots(w http.ResponseWriter, r *http.Request) ([]int64, bool) {
	links, err := e.s.readLinks(r.Context())
	if err != nil {
		e.internalError(w, "Could not read the pairing.", err)
		return nil, false
	}
	slots := make([]int64, len(links))
	for i, link := range links {
		slots[i] = link.Link.Slot
	}
	return slots, true
}

// peerParam is the slot the peer parameter names, or 0 without one.
func (e *externalServer) peerParam(w http.ResponseWriter, r *http.Request, peer *int64) (int64, bool) {
	if peer == nil {
		return 0, true
	}
	slots, ok := e.linkSlots(w, r)
	if !ok {
		return 0, false
	}
	if !slices.Contains(slots, *peer) {
		reason := extgen.PeerNotFound
		writeExternalError(w, e.s, http.StatusNotFound, extgen.Error{
			Code: extgen.ErrorCodeNotFound, Reason: &reason, Message: "This VVMDM reads no VVMDM with this id.",
		})
		return 0, false
	}
	return *peer, true
}

// peerVideos is the slot of the one link whose videos items name, turning their ids into that link's own, or 0
// when they name this node's. An id of a slot without a link stays for this node's lookup, which misses it.
// It answers mixed_nodes when items name the videos of two nodes.
func peerVideos[T any](
	e *externalServer, w http.ResponseWriter, r *http.Request, items []T, ref func(*T) *extgen.VideoRef,
) (int64, bool) {
	remote := func(item *T) (int64, bool) {
		id := valueOrZero(ref(item).Id)
		return id, domain.IsRemoteID(id)
	}
	if !slices.ContainsFunc(items, func(item T) bool { _, ok := remote(&item); return ok }) {
		return 0, true
	}
	links, ok := e.linkSlots(w, r)
	if !ok {
		return 0, false
	}
	var slot int64
	for i := range items {
		var next int64
		if id, ok := remote(&items[i]); ok && slices.Contains(links, domain.RemoteSlot(id)) {
			next = domain.RemoteSlot(id)
		}
		if i > 0 && next != slot {
			reason := extgen.MixedNodes
			e.invalidRequest(w, &reason, "One request can name the videos of one VVMDM only. Nothing was changed.")
			return 0, false
		}
		slot = next
	}
	if slot != 0 {
		for i := range items {
			id := domain.FromRemoteID(*ref(&items[i]).Id)
			ref(&items[i]).Id = &id
		}
	}
	return slot, true
}

// externalForward is a request for the external operation at path of the link in slot, in that link's ids.
type externalForward struct {
	slot  int64
	path  string
	query url.Values
	// body, when set, makes the request a write, which has no response timeout: it may extract frames there.
	body any
}

func (f externalForward) request(r *http.Request) (*http.Request, error) {
	target := url.URL{Path: externalAPIBase + f.path, RawQuery: f.query.Encode()}
	if f.body == nil {
		return http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	}
	var payload bytes.Buffer
	encoder := json.NewEncoder(&payload)
	// Escaping would grow a body past the limit the caller kept to.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(f.body); err != nil {
		return nil, err
	}
	out, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.String(), &payload)
	if err == nil {
		out.Header.Set("Content-Type", "application/json")
	}
	return out, err
}

// forwardExternal answers r with the link's answer to f, rewritten into this node's ids, or with its error.
func forwardExternal[T any](
	e *externalServer, w http.ResponseWriter, r *http.Request, f externalForward, rewrite func(*T, domain.VocabularyJoin),
) {
	// Read the names first: a failure after the link applied a write would hide that it did.
	join, err := e.s.vocabularyJoin(r.Context(), f.slot)
	if err != nil {
		e.internalError(w, "Could not read the names of tags, people and organizations.", err)
		return
	}
	req, err := f.request(r)
	if err != nil {
		e.internalError(w, "Could not forward the request to the other VVMDM.", err)
		return
	}
	if e.s.peerLink == nil {
		e.peerUnreachable(w, domain.ErrPeerUnreachable)
		return
	}
	resp, err := e.s.peerLink.Forward(req, f.slot, false, f.body != nil)
	if err != nil {
		e.peerUnreachable(w, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxForwardedExternal))
	if err != nil {
		e.peerUnreachable(w, err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		e.writePeerError(w, resp.StatusCode, raw)
		return
	}
	var answer T
	if err := json.Unmarshal(raw, &answer); err != nil {
		e.internalError(w, "The other VVMDM answered in an unexpected form.", err)
		return
	}
	rewrite(&answer, join)
	writeExternalBody(w, e.s, answer)
}

// writePeerError keeps the link's error, whose index and field name the forwarded request's own items.
func (e *externalServer) writePeerError(w http.ResponseWriter, status int, raw []byte) {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		// A release that does not take the peer credential on its external API refuses it before the operation.
		reason := extgen.PeerUnsupported
		writeExternalError(w, e.s, http.StatusServiceUnavailable, extgen.Error{
			Code: extgen.ErrorCodeServiceUnavailable, Reason: &reason,
			Message: "The other VVMDM runs a release without this operation. Update it and try again. Nothing was changed.",
		})
		return
	}
	var problem extgen.Error
	if err := json.Unmarshal(raw, &problem); err != nil || problem.Code == "" || status < http.StatusBadRequest {
		e.internalError(w, "The other VVMDM answered in an unexpected form.", errors.Join(errPeerAnswer, err))
		return
	}
	writeExternalError(w, e.s, status, problem)
}

func (e *externalServer) peerUnreachable(w http.ResponseWriter, err error) {
	e.s.logger.Info("could not forward an external request", slog.Any("error", err))
	reason := extgen.PeerUnreachable
	writeExternalError(w, e.s, http.StatusServiceUnavailable, extgen.Error{
		Code: extgen.ErrorCodeServiceUnavailable, Reason: &reason, Message: "The other VVMDM is not reachable.",
	})
}

// peerCursor marks a cursor with the link it pages, so it is refused for another node's list.
func peerCursor(slot int64) string { return "p" + strconv.FormatInt(slot, 10) + "." }

func (e *externalServer) listPeerVideos(w http.ResponseWriter, r *http.Request, slot int64, q domain.ExternalVideoQuery) {
	query := url.Values{"limit": {strconv.Itoa(q.Limit)}}
	if q.Cursor != "" {
		cursor, ok := strings.CutPrefix(q.Cursor, peerCursor(slot))
		if !ok {
			e.invalidCursor(w)
			return
		}
		query.Set("cursor", cursor)
	}
	forwardExternal(e, w, r, externalForward{slot: slot, path: "/videos", query: query}, rewriteExternalVideoPage)
}

// lookupPeerVideo looks ref up on the link its id or peer names; handled is false for this node's own video.
func (e *externalServer) lookupPeerVideo(
	w http.ResponseWriter, r *http.Request, peer *int64, ref domain.VideoRef,
) (handled bool) {
	slot, ok := e.peerParam(w, r, peer)
	if !ok {
		return true
	}
	query := url.Values{}
	switch {
	case domain.IsRemoteID(ref.ID):
		links, ok := e.linkSlots(w, r)
		if !ok {
			return true
		}
		if slot = domain.RemoteSlot(ref.ID); !slices.Contains(links, slot) {
			return false
		}
		query.Set("id", strconv.FormatInt(domain.FromRemoteID(ref.ID), 10))
	case slot == 0:
		return false
	case ref.ContentKey != "":
		query.Set("contentKey", ref.ContentKey)
	default:
		query.Set("path", ref.Path)
	}
	forwardExternal(e, w, r, externalForward{slot: slot, path: "/videos/lookup", query: query}, rewriteExternalVideo)
	return true
}

// peerWorkInfoItems gives items the people and organizations of the link in slot, joined by name and created
// there when missing; it answers w and reports false when it cannot.
func (e *externalServer) peerWorkInfoItems(w http.ResponseWriter, r *http.Request, slot int64, items []workInfoItem) bool {
	names := rememberCreated(e.s.peerEditVocabulary(r, slot))
	for i := range items {
		var info gen.WorkInfoInput
		err := json.Unmarshal(items[i].WorkInfo, &info)
		if err == nil {
			err = translateWorkInfoCredits(&info, names)
		}
		if err == nil {
			items[i].WorkInfo, err = withTranslatedCredits(items[i].WorkInfo, info)
		}
		if err != nil {
			e.writeWorkInfoCreditError(w, i, err)
			return false
		}
	}
	return true
}

// localWorkInfoCredits turns the links' people and organizations in changes into this node's by name, created here
// when missing; it answers w and reports false when it cannot.
func (e *externalServer) localWorkInfoCredits(w http.ResponseWriter, r *http.Request, changes []domain.WorkInfoChange) bool {
	names := rememberCreated(e.s.localEditVocabulary(r, e.s.linkEntryCache(r)))
	for i := range changes {
		values := changes[i].Patch.Values
		err := localCreditRefs(names, domain.VocabularyPerson, values.People, "people[%d].person.id",
			func(p *domain.WorkPerson) *domain.CreditRef { return &p.Person })
		if err == nil {
			err = localCreditRefs(names, domain.VocabularyOrganization, values.Organizations, "organizations[%d].organization.id",
				func(o *domain.WorkOrganization) *domain.CreditRef { return &o.Organization })
		}
		if err != nil {
			e.writeWorkInfoCreditError(w, i, err)
			return false
		}
	}
	return true
}

func localCreditRefs[T any](
	names editVocabulary, kind domain.VocabularyKind, items []T, field string, refOf func(*T) *domain.CreditRef,
) error {
	for i := range items {
		ref := refOf(&items[i])
		id, err := translateID(names, kind, ref.ID, fmt.Sprintf(field, i), true)
		if err != nil {
			return err
		}
		ref.ID = id
	}
	return nil
}

// writeWorkInfoCreditError answers a person or organization of item index that has no counterpart on the video's node.
func (e *externalServer) writeWorkInfoCreditError(w http.ResponseWriter, index int, err error) {
	var provisional *provisionalPersonError
	switch {
	case errors.As(err, &provisional):
		e.writeWorkInfoFailure(w, workInfoFailure{
			status: http.StatusBadRequest, code: string(codeInvalidRequest),
			reason: string(extgen.ProvisionalPersonRemote), field: provisional.field,
			message: "Item " + strconv.Itoa(index) + ": A person without a name cannot be set on another VVMDM's video.",
		}, &index)
	case errors.Is(err, errPeerPart):
		e.peerUnreachable(w, err)
	default:
		e.writeWorkInfoItemsError(w, &domain.WorkInfoAtError{Index: index, Err: err})
	}
}

// withTranslatedCredits is raw with the people and organizations of info. The other properties stay as sent,
// because re-encoding info would drop a null, which clears its property.
func withTranslatedCredits(raw json.RawMessage, info gen.WorkInfoInput) (json.RawMessage, error) {
	var properties bodyFields
	if err := json.Unmarshal(raw, &properties); err != nil {
		return nil, err
	}
	for name := range properties {
		var err error
		switch {
		case strings.EqualFold(name, string(domain.WorkInfoPeople)):
			properties[name], err = json.Marshal(info.People)
		case strings.EqualFold(name, string(domain.WorkInfoOrganizations)):
			properties[name], err = json.Marshal(info.Organizations)
		}
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(properties)
}

func rewriteExternalVideoPage(page *extgen.ExternalVideoPage, join domain.VocabularyJoin) {
	for i := range page.Items {
		rewriteExternalVideo(&page.Items[i], join)
	}
	if page.NextCursor != "" {
		page.NextCursor = peerCursor(join.Slot) + page.NextCursor
	}
}

func rewriteExternalVideo(video *extgen.ExternalVideo, join domain.VocabularyJoin) {
	video.Id = join.Remote(video.Id)
	rewriteExternalTags(video.Tags, join)
	rewriteExternalCredits(&video.WorkInfo, join)
}

func rewriteExternalTags(tags []extgen.ExternalVideoTag, join domain.VocabularyJoin) {
	for i := range tags {
		tags[i].Id = join.Tag(tags[i].Id, tags[i].Name)
	}
}

func rewriteExternalCredits(info *extgen.WorkInfo, join domain.VocabularyJoin) {
	for i := range info.People {
		person := &info.People[i].Person
		person.Id = join.Person(person.Id, person.Name)
	}
	for i := range info.Organizations {
		organization := &info.Organizations[i].Organization
		organization.Id = join.Organization(organization.Id, organization.Name)
	}
}

func rewriteExternalVideoTags(out *extgen.VideoTagsResponse, join domain.VocabularyJoin) {
	for i := range out.Items {
		out.Items[i].Video.Id = join.Remote(out.Items[i].Video.Id)
		rewriteExternalTags(out.Items[i].Tags, join)
	}
}

func rewriteExternalDisplayNames(out *extgen.VideoDisplayNamesResponse, join domain.VocabularyJoin) {
	for i := range out.Items {
		out.Items[i].Video.Id = join.Remote(out.Items[i].Video.Id)
	}
}

func rewriteExternalThumbnails(out *extgen.VideoThumbnailsResponse, join domain.VocabularyJoin) {
	for i := range out.Items {
		out.Items[i].Video.Id = join.Remote(out.Items[i].Video.Id)
	}
}

func rewriteExternalVideoImage(out *extgen.VideoImageResponse, join domain.VocabularyJoin) {
	out.Video.Id = join.Remote(out.Video.Id)
}

func rewriteExternalWorkInfo(out *extgen.VideoWorkInfoResponse, join domain.VocabularyJoin) {
	for i := range out.Items {
		out.Items[i].Video.Id = join.Remote(out.Items[i].Video.Id)
		rewriteExternalCredits(&out.Items[i].WorkInfo, join)
	}
}
