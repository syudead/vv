package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// A confirmation, rejection or kind is kept per node, so a bulk one changes each tag on the node its id names
// (docs/design-docs/peer-library.md#operations-over-a-selection).

// batchTagsOnEachNode applies req to this node's tags here and to each link's own tags there, the links first, so a
// link that is down leaves this node unchanged.
func (s *server) batchTagsOnEachNode(r *http.Request, req domain.TagBatchRequest, ids []int64) (gen.TagBatchResponse, error) {
	unique := uniqueInt64s(ids)
	local, remote := domain.SlotIDs(unique)
	slots := slices.Sorted(maps.Keys(remote))
	if connected, err := s.linksConnected(r.Context(), slots); err != nil || !connected {
		return gen.TagBatchResponse{}, errors.Join(err, domain.ErrPeerUnreachable)
	}
	kindName, err := s.batchKindName(r, req)
	if err != nil {
		return gen.TagBatchResponse{}, err
	}
	var all domain.TagBatchOutcome
	for _, slot := range slots {
		body := gen.TagBatchRequest{Action: gen.TagBatchRequestAction(req.Action), Ids: remote[slot]}
		if kindName != "" {
			kindID, err := s.tagKindNamed(r, slot, kindName)
			if err != nil {
				return gen.TagBatchResponse{}, err
			}
			body.KindId = &kindID
		}
		var answer gen.TagBatchResponse
		err := s.peerCall(r, slot, http.MethodPost, "/api/tags/batch", nil, body, &answer)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return gen.TagBatchResponse{}, err
		}
		join := domain.VocabularyJoin{Slot: slot}
		for _, ids := range []*[]int64{&answer.AppliedIds, &answer.NotApplicableIds} {
			rewriteRemoteIDs(ids, join)
		}
		all.AppliedIDs = append(all.AppliedIDs, answer.AppliedIds...)
		all.NotApplicableIDs = append(all.NotApplicableIDs, answer.NotApplicableIds...)
	}
	if len(local) > 0 {
		if kindName != "" {
			if req.KindID, err = s.tagKindNamed(r, 0, kindName); err != nil {
				return gen.TagBatchResponse{}, err
			}
		}
		outcome, err := s.tags.BatchTags(r.Context(), req, local)
		if err != nil {
			return gen.TagBatchResponse{}, err
		}
		all.AppliedIDs = append(all.AppliedIDs, outcome.AppliedIDs...)
		all.NotApplicableIDs = append(all.NotApplicableIDs, outcome.NotApplicableIDs...)
	}
	return batchDeleteResponse(unique, nil, all), nil
}

// batchKindName is the name of the kind req sets, "" for another action.
func (s *server) batchKindName(r *http.Request, req domain.TagBatchRequest) (string, error) {
	if req.Action != domain.TagBatchSetKind {
		return "", nil
	}
	kinds, err := s.nodeTagKinds(r, domain.RemoteSlot(req.KindID))
	if err != nil {
		return "", err
	}
	id := req.KindID
	if domain.IsRemoteID(id) {
		id = domain.FromRemoteID(id)
	}
	for _, kind := range kinds {
		if kind.ID == id {
			return kind.Name, nil
		}
	}
	return "", domain.ErrTagKindNotFound
}

// nodeTagKinds are the kinds of the link in slot, or this node's for slot 0, in that node's ids.
func (s *server) nodeTagKinds(r *http.Request, slot int64) ([]domain.TagKind, error) {
	if slot == 0 {
		return s.tags.ListTagKinds(r.Context())
	}
	var answer gen.TagKindList
	if err := s.peerGet(r, slot, "/api/tag-kinds", url.Values{}, &answer); err != nil {
		return nil, err
	}
	kinds := make([]domain.TagKind, len(answer.Items))
	for i, kind := range answer.Items {
		kinds[i] = domain.TagKind{ID: kind.Id, Name: kind.Name}
	}
	return kinds, nil
}

// tagKindNamed is the id of the kind named name on the node of slot, this node for slot 0, created there when
// missing.
func (s *server) tagKindNamed(r *http.Request, slot int64, name string) (int64, error) {
	kinds, err := s.nodeTagKinds(r, slot)
	if err != nil {
		return 0, err
	}
	for _, kind := range kinds {
		if kind.Name == name {
			return kind.ID, nil
		}
	}
	if slot == 0 {
		kind, err := s.tags.CreateTagKind(r.Context(), name)
		return kind.ID, err
	}
	var created gen.TagKind
	err = s.peerCall(r, slot, http.MethodPost, "/api/tag-kinds", nil, gen.TagKindNameRequest{Name: name}, &created)
	return created.Id, err
}

// addLinkImpact adds what action changes on the links to impact, which counts this node's tags of ids: each link's
// own tags, and for a deletion or merge, which reach every link by name, the tags of the same names. A link that
// does not answer is left out.
func (s *server) addLinkImpact(r *http.Request, action domain.TagImpactAction, ids []int64, impact domain.TagImpact) (domain.TagImpact, error) {
	slots := s.connectedSlots(r.Context())
	if len(slots) == 0 {
		return impact, nil
	}
	local, remote := domain.SlotIDs(uniqueInt64s(ids))
	joined := map[int64][]int64{}
	if action != domain.TagImpactReject {
		sent, err := s.sentTagNames(r.Context(), action, local)
		if err != nil {
			return impact, err
		}
		joined = s.joinedLinkTags(r, slots, remote, sent)
	}
	for _, slot := range slots {
		own, err := s.linkImpact(r, slot, action, remote[slot])
		if err == nil && len(joined[slot]) > 0 {
			var all gen.TagImpactResponse
			all, err = s.linkImpact(r, slot, action, unionIDs(remote[slot], joined[slot]))
			own.VideoCount = all.VideoCount
		}
		if err != nil {
			s.logger.Info("the count leaves out a read VVMDM", slog.Int64("slot", slot), slog.Any("error", err))
			continue
		}
		impact.TagCount += own.TagCount
		impact.VideoCount += own.VideoCount
	}
	return impact, nil
}

// joinedLinkTags are each link's tags that a change by name reaches beside its own of remote: those named in sent,
// this node's names, or as a tag of remote on any link.
func (s *server) joinedLinkTags(
	r *http.Request, slots []int64, remote map[int64][]int64, sent map[string]bool,
) map[int64][]int64 {
	entries := make(map[int64][]domain.LinkVocabularyEntry, len(slots))
	for _, slot := range slots {
		listed, err := s.peerRequestEntries(r, slot, domain.VocabularyTag)
		if err != nil {
			s.logger.Info("the count leaves out a read VVMDM", slog.Int64("slot", slot), slog.Any("error", err))
			continue
		}
		entries[slot] = listed
		for _, entry := range listed {
			if slices.Contains(remote[slot], entry.ID) {
				sent[entry.Name] = true
			}
		}
	}
	joined := make(map[int64][]int64, len(slots))
	for slot, listed := range entries {
		for _, entry := range listed {
			if sent[entry.Name] && !slices.Contains(remote[slot], entry.ID) {
				joined[slot] = append(joined[slot], entry.ID)
			}
		}
	}
	return joined
}

// sentTagNames are the names of this node's tags of ids that action also sends to the links; a deletion leaves a
// tentative tag alone.
func (s *server) sentTagNames(ctx context.Context, action domain.TagImpactAction, ids []int64) (map[string]bool, error) {
	names, err := s.tags.TagNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	sent := make(map[string]bool, len(names))
	for _, name := range names {
		if action == domain.TagImpactDelete {
			owner, _, err := s.tags.LookupTagName(ctx, name)
			if err != nil {
				return nil, err
			}
			if owner.Tentative {
				continue
			}
		}
		sent[name] = true
	}
	return sent, nil
}

func (s *server) linkImpact(r *http.Request, slot int64, action domain.TagImpactAction, ids []int64) (gen.TagImpactResponse, error) {
	var answer gen.TagImpactResponse
	if len(ids) == 0 {
		return answer, nil
	}
	err := s.peerCall(r, slot, http.MethodPost, "/api/tags/impact", nil,
		gen.TagImpactRequest{Action: gen.TagImpactRequestAction(action), Ids: ids}, &answer)
	return answer, err
}
