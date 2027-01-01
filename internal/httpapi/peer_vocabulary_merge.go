package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// vocabularyMerge is a merge of sources into a destination, split into the change by name for the links and the
// merge by id here.
type vocabularyMerge struct {
	change domain.VocabularyChange
	// target is this node's destination, 0 when the destination is a link's.
	target   int64
	sources  []int64
	notFound []int64
	// sent holds the names of the links' own sources the change carries.
	sent map[int64]string
}

// planMerge reports found false when target names nothing on any node. A local id without a name, such as a
// provisional person, merges here by id only, since no link can be told about it; the local merge reports a
// local id that does not exist. A name another entry of the same node shares names no single entry of a link, so
// such a source is merged by id only and a shared destination name sends nothing.
func (s *server) planMerge(r *http.Request, kind domain.VocabularyKind, target int64, sources []int64) (vocabularyMerge, bool, error) {
	unique := uniqueInt64s(sources)
	names, shared, err := s.vocabulary.Names(r.Context(), s.links(), kind, append([]int64{target}, unique...))
	if err != nil {
		return vocabularyMerge{}, false, err
	}
	into, named := names[target]
	if !named && domain.IsRemoteID(target) {
		return vocabularyMerge{}, false, nil
	}
	plan := vocabularyMerge{
		change:  domain.VocabularyChange{Kind: kind, Action: domain.VocabularyMerge, Into: into},
		sources: []int64{}, notFound: []int64{}, sent: map[int64]string{},
	}
	if !domain.IsRemoteID(target) {
		plan.target = target
	}
	sent := map[string]bool{}
	for _, id := range unique {
		name, named := names[id]
		sendable := named && into != "" && !shared[into] && !shared[name]
		if !domain.IsRemoteID(id) {
			plan.sources = append(plan.sources, id)
		} else if !sendable {
			plan.notFound = append(plan.notFound, id)
			continue
		} else {
			plan.sent[id] = name
		}
		if sendable && !sent[name] {
			sent[name] = true
			plan.change.Sources = append(plan.change.Sources, name)
		}
	}
	return plan, true, nil
}

// mergeSide is how one kind merges here once the links have merged.
type mergeSide struct {
	kind     domain.VocabularyKind
	notFound func(w http.ResponseWriter)
	fail     func(w http.ResponseWriter, err error)
	// entry is this node's entry named name, created when absent.
	entry func(ctx context.Context, name string) (int64, error)
	merge func(w http.ResponseWriter, r *http.Request, target int64, sources, notFound []int64)
	// remote answers with the destination of the link in slot when nothing merges here.
	remote func(w http.ResponseWriter, r *http.Request, slot int64, name string, notFound []int64)
}

// mergeOnBothNodes merges by name on every link, then this node's sources into its entry of the destination's
// name, which is created when only links held it.
func (s *server) mergeOnBothNodes(w http.ResponseWriter, r *http.Request, target int64, sources []int64, side mergeSide) {
	plan, found, err := s.planMerge(r, side.kind, target, sources)
	switch {
	case err != nil:
		s.vocabularyFailure(w, err)
		return
	case !found:
		side.notFound(w)
		return
	}
	if len(plan.change.Sources) > 0 {
		outcome, ok := s.sendVocabulary(w, r, plan.change)
		if !ok {
			return
		}
		for _, id := range uniqueInt64s(sources) {
			if name, sent := plan.sent[id]; sent && slices.Contains(outcome.SkippedBySlot[domain.RemoteSlot(id)], name) {
				plan.notFound = append(plan.notFound, id)
			}
		}
	}
	if plan.target == 0 && len(plan.sources) > 0 {
		if plan.target, err = side.entry(r.Context(), plan.change.Into); err != nil {
			side.fail(w, err)
			return
		}
	}
	if plan.target == 0 {
		side.remote(w, r, domain.RemoteSlot(target), plan.change.Into, plan.notFound)
		return
	}
	side.merge(w, r, plan.target, plan.sources, plan.notFound)
}

// mergeOnPeer merges one link's sources into that link's target by id, after the other links merged the same names.
// Ids in the offset form name no entry of this node, so nothing merges here, and a provisional person, such as the
// one a face split makes, has no name to send.
func (s *server) mergeOnPeer(w http.ResponseWriter, r *http.Request, api creditKindAPI, target int64, sources []int64) {
	if !s.mergeOnOtherLinks(w, r, domain.VocabularyKindOf(api.kind), target, sources) {
		return
	}
	peerSources := slices.Clone(sources)
	toPeer(&peerSources)
	collection := peopleMerge.path
	if api.kind == domain.CreditOrganization {
		collection = organizationsMerge.path
	}
	var answer struct {
		NotFoundIds  []int64           `json:"notFoundIds"`
		Person       *gen.Person       `json:"person,omitempty"`
		Organization *gen.Organization `json:"organization,omitempty"`
	}
	slot := domain.RemoteSlot(target)
	err := s.peerCall(r, slot, http.MethodPost, collection+"/"+strconv.FormatInt(domain.FromRemoteID(target), 10)+"/merge",
		url.Values{}, gen.CreditMergeRequest{SourceIds: peerSources}, &answer)
	var refusal *peerRefusal
	switch {
	case errors.As(err, &refusal) && refusal.problem != nil:
		s.writeErrorBody(w, refusal.status, *refusal.problem)
		return
	case err != nil:
		s.vocabularyFailure(w, err)
		return
	}
	join, err := s.vocabularyJoin(r.Context(), slot)
	if err != nil {
		s.vocabularyFailure(w, err)
		return
	}
	if answer.Person != nil {
		merged := gen.PersonMergeResponse{Person: *answer.Person, NotFoundIds: nonNilIDs(answer.NotFoundIds)}
		rewriteRemotePersonMerge(&merged, join)
		s.writeCreditBody(w, http.StatusOK, merged)
		return
	}
	if answer.Organization != nil {
		merged := gen.OrganizationMergeResponse{Organization: *answer.Organization, NotFoundIds: nonNilIDs(answer.NotFoundIds)}
		rewriteRemoteOrganizationMerge(&merged, join)
		s.writeCreditBody(w, http.StatusOK, merged)
		return
	}
	s.internalError(w, "The other VVMDM answered the merge without the "+string(api.kind)+".", nil)
}

func rewriteRemotePersonMerge(merged *gen.PersonMergeResponse, join domain.VocabularyJoin) {
	rewriteRemotePerson(&merged.Person, join)
	rewriteRemoteIDs(&merged.NotFoundIds, join)
}

func rewriteRemoteOrganizationMerge(merged *gen.OrganizationMergeResponse, join domain.VocabularyJoin) {
	rewriteRemoteOrganizationEntity(&merged.Organization, join)
	rewriteRemoteIDs(&merged.NotFoundIds, join)
}

// mergeOnOtherLinks merges by name, on every link but the target's, the named entries of a merge the target's link
// makes by id; with one link it does nothing.
func (s *server) mergeOnOtherLinks(w http.ResponseWriter, r *http.Request, kind domain.VocabularyKind, target int64, sources []int64) bool {
	links, err := s.readLinks(r.Context())
	if err != nil || len(links) < 2 {
		return true
	}
	plan, found, err := s.planMerge(r, kind, target, sources)
	switch {
	case err != nil:
		s.vocabularyFailure(w, err)
		return false
	case !found || len(plan.change.Sources) == 0:
		return true
	}
	_, ok := s.sendVocabularyExcept(w, r, plan.change, domain.RemoteSlot(target))
	return ok
}

// peerEntryNamed is the entry named name of the link in slot from its whole list at path, in this node's id space.
func peerEntryNamed[T any](s *server, r *http.Request, slot int64, path string, rewrite func(*T, domain.VocabularyJoin),
	nameOf func(T) string, name string,
) (T, bool, error) {
	var answer struct {
		Items []T `json:"items"`
	}
	var zero T
	if err := s.peerGet(r, slot, path, url.Values{}, &answer); err != nil {
		return zero, false, err
	}
	join, err := s.vocabularyJoin(r.Context(), slot)
	if err != nil {
		return zero, false, err
	}
	for _, item := range answer.Items {
		if nameOf(item) == name {
			rewrite(&item, join)
			return item, true, nil
		}
	}
	return zero, false, nil
}

// unionIDs is a followed by the ids of b it lacks.
func unionIDs(a, b []int64) []int64 {
	return uniqueInt64s(append(append([]int64{}, a...), b...))
}

func (s *server) tagMergeSide() mergeSide {
	notFound := func(w http.ResponseWriter) { s.writeTagError(w, domain.ErrTagNotFound, "") }
	return mergeSide{
		kind:     domain.VocabularyTag,
		notFound: notFound,
		fail:     func(w http.ResponseWriter, err error) { s.writeTagError(w, err, "") },
		entry: func(ctx context.Context, name string) (int64, error) {
			owner, found, err := s.tags.LookupTagName(ctx, name)
			if err != nil || found {
				return owner.ID, err
			}
			tag, err := s.tags.CreateTag(ctx, name)
			return tag.ID, err
		},
		merge: s.mergeTagsHere,
		remote: func(w http.ResponseWriter, r *http.Request, slot int64, name string, missing []int64) {
			tag, found, err := peerEntryNamed(s, r, slot, "/api/tags", rewriteRemoteTag, func(tag gen.Tag) string { return tag.Name }, name)
			switch {
			case err != nil:
				s.vocabularyFailure(w, err)
			case !found:
				notFound(w)
			default:
				w.Header().Set("Cache-Control", cacheNoStore)
				writeJSON(w, http.StatusOK, gen.TagMergeResponse{Tag: tag, NotFoundIds: missing}, s.logger)
			}
		},
	}
}

func (s *server) creditMergeSide(api creditKindAPI) mergeSide {
	notFound := func(w http.ResponseWriter) { s.writeCreditError(w, api, domain.ErrNotFound) }
	return mergeSide{
		kind:     domain.VocabularyKindOf(api.kind),
		notFound: notFound,
		fail:     func(w http.ResponseWriter, err error) { s.writeCreditError(w, api, err) },
		entry: func(ctx context.Context, name string) (int64, error) {
			join, err := s.vocabularyJoin(ctx, 0)
			if err != nil {
				return 0, err
			}
			holders := join.People
			if api.kind == domain.CreditOrganization {
				holders = join.Organizations
			}
			if id, found := holders[name]; found {
				return id, nil
			}
			credit, err := s.credits.Create(ctx, api.kind, domain.CreditInput{Names: []domain.CreditName{{Name: name}}})
			return credit.ID, err
		},
		merge: func(w http.ResponseWriter, r *http.Request, target int64, sources, missing []int64) {
			s.mergeCreditsHere(w, r, api, target, sources, missing)
		},
		remote: func(w http.ResponseWriter, r *http.Request, slot int64, name string, missing []int64) {
			body, found, err := s.peerCreditMerged(r, slot, api.kind, name, missing)
			switch {
			case err != nil:
				s.vocabularyFailure(w, err)
			case !found:
				notFound(w)
			default:
				s.writeCreditBody(w, http.StatusOK, body)
			}
		},
	}
}

// peerCreditMerged is the merge answer with the person or organization named name of the link in slot as the
// destination.
func (s *server) peerCreditMerged(r *http.Request, slot int64, kind domain.CreditKind, name string, missing []int64) (any, bool, error) {
	if kind == domain.CreditPerson {
		person, found, err := peerEntryNamed(s, r, slot, peopleMerge.path, peopleMerge.rewrite,
			func(person gen.Person) string { return person.Name }, name)
		return gen.PersonMergeResponse{Person: person, NotFoundIds: missing}, found, err
	}
	organization, found, err := peerEntryNamed(s, r, slot, organizationsMerge.path, organizationsMerge.rewrite,
		func(organization gen.Organization) string { return organization.Name }, name)
	return gen.OrganizationMergeResponse{Organization: organization, NotFoundIds: missing}, found, err
}

// batchDeleteOnBothNodes deletes the tags of ids on every link by name, one request each, and then this node's.
// A deletion takes confirmed tags only, so a tag tentative here is not sent and stays inapplicable.
func (s *server) batchDeleteOnBothNodes(w http.ResponseWriter, r *http.Request, req domain.TagBatchRequest, ids []int64) {
	unique := uniqueInt64s(ids)
	names, err := s.vocabularyNames(r, domain.VocabularyTag, unique)
	if err != nil {
		s.vocabularyFailure(w, err)
		return
	}
	applied := map[int64]bool{}
	local := []int64{}
	for _, id := range unique {
		name, found := names[id]
		if !found {
			continue
		}
		if !domain.IsRemoteID(id) {
			local = append(local, id)
			owner, _, err := s.tags.LookupTagName(r.Context(), name)
			if err != nil {
				s.internalError(w, "Could not update the tags.", err)
				return
			}
			if owner.Tentative {
				continue
			}
		}
		outcome, ok := s.sendVocabulary(w, r, domain.VocabularyChange{Kind: domain.VocabularyTag, Action: domain.VocabularyDelete, Name: name})
		if !ok {
			return
		}
		applied[id] = outcome.Changed
	}
	var outcome domain.TagBatchOutcome
	if len(local) > 0 {
		if outcome, err = s.tags.BatchTags(r.Context(), req, local); err != nil {
			s.internalError(w, "Could not update the tags.", err)
			return
		}
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, batchDeleteResponse(unique, applied, outcome), s.logger)
}

// batchDeleteResponse sorts ids in input order: a local id as the local batch reported it, a remote id applied
// when a link deleted it, and anything else not found.
func batchDeleteResponse(ids []int64, remoteApplied map[int64]bool, local domain.TagBatchOutcome) gen.TagBatchResponse {
	body := gen.TagBatchResponse{AppliedIds: []int64{}, NotFoundIds: []int64{}, NotApplicableIds: []int64{}}
	appliedHere := map[int64]bool{}
	for _, id := range local.AppliedIDs {
		appliedHere[id] = true
	}
	inapplicable := map[int64]bool{}
	for _, id := range local.NotApplicableIDs {
		inapplicable[id] = true
	}
	for _, id := range ids {
		switch {
		case appliedHere[id] || (domain.IsRemoteID(id) && remoteApplied[id]):
			body.AppliedIds = append(body.AppliedIds, id)
		case inapplicable[id]:
			body.NotApplicableIds = append(body.NotApplicableIds, id)
		default:
			body.NotFoundIds = append(body.NotFoundIds, id)
		}
	}
	return body
}
