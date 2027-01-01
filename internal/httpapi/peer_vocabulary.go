package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// vocabularyJoin holds this node's names for rewriting the peer's answers; without a library nothing joins.
func (s *server) vocabularyJoin(ctx context.Context, slot int64) (domain.VocabularyJoin, error) {
	if s.videos == nil {
		return domain.VocabularyJoin{Slot: slot}, nil
	}
	join, err := s.videos.VocabularyJoin(ctx)
	return join.InSlot(slot), err
}

// mergesVocabulary reports whether the tag, kind, person and organization lists answer with every node's entries.
func (s *server) mergesVocabulary(ctx context.Context) bool {
	return s.readsPeer(ctx)
}

// peerVocabularies reads the whole list at path of every connected link at once and rewrites each into this node's
// id space, in slot order; a link that does not answer leaves its entries out, and one that is not connected is
// not asked.
func peerVocabularies[T any](s *server, r *http.Request, path string, rewrite func(*T, domain.VocabularyJoin)) ([][]T, error) {
	slots := s.connectedSlots(r.Context())
	if len(slots) == 0 {
		return nil, nil
	}
	join, err := s.vocabularyJoin(r.Context(), 0)
	if err != nil {
		return nil, err
	}
	parts := make([][]T, len(slots))
	var wg sync.WaitGroup
	for i, slot := range slots {
		wg.Go(func() {
			var answer struct {
				Items []T `json:"items"`
			}
			if err := s.peerGet(r, slot, path, url.Values{}, &answer); err != nil {
				s.logger.Info("the list leaves out a read VVMDM", slog.String("path", path), slog.Int64("slot", slot),
					slog.Any("error", err))
				return
			}
			linkJoin := join.InSlot(slot)
			for j := range answer.Items {
				rewrite(&answer.Items[j], linkJoin)
			}
			parts[i] = answer.Items
		})
	}
	wg.Wait()
	return parts, nil
}

// mergeVocabularies joins each link's entries into local by name in slot order, so an entry no node before it holds
// keeps the remote id of the first link holding it.
func mergeVocabularies[T any](
	local []T, links [][]T, entry func(T) domain.VocabularyEntry[T], add func(local, peer T) T,
) []domain.VocabularyEntry[T] {
	merged := vocabularyEntries(local, entry)
	for _, part := range links {
		merged = domain.MergeVocabulary(merged, vocabularyEntries(part, entry), add)
	}
	return merged
}

// vocabularyEntries pairs each value with what merging, searching and sorting read from it.
func vocabularyEntries[T any](values []T, entry func(T) domain.VocabularyEntry[T]) []domain.VocabularyEntry[T] {
	entries := make([]domain.VocabularyEntry[T], len(values))
	for i, value := range values {
		entries[i] = entry(value)
		entries[i].Value = value
	}
	return entries
}

// vocabularyPage keeps the merged entries keep accepts, sorts them and pages them as one node's list does.
func vocabularyPage[T any](
	merged []domain.VocabularyEntry[T], keep func(domain.VocabularyEntry[T]) bool, sort domain.TagSort, cursor string, limit int,
) (items []T, total int, next *string, err error) {
	kept := slices.DeleteFunc(merged, func(entry domain.VocabularyEntry[T]) bool { return !keep(entry) })
	domain.SortVocabulary(kept, sort)
	page, nextCursor, err := domain.PageVocabulary(kept, sort, cursor, limit)
	if err != nil {
		return nil, 0, nil, err
	}
	items = make([]T, len(page))
	for i, entry := range page {
		items[i] = entry.Value
	}
	return items, len(kept), optionalString(nextCursor), nil
}

func tagEntry(tag gen.Tag) domain.VocabularyEntry[gen.Tag] {
	return domain.VocabularyEntry[gen.Tag]{
		ID: tag.Id, Name: tag.Name, Count: tag.VideoCount, CreatedAt: tag.CreatedAt.Unix(),
		Names: append([]string{tag.Name}, tag.Synonyms...),
	}
}

// addTags sums the video counts; the rest is the local tag's, as synonyms, kinds and the tentative state stay
// with each node.
func addTags(local, peer gen.Tag) gen.Tag {
	local.VideoCount += peer.VideoCount
	return local
}

func tagKindFilterMatches(filter domain.TagKindFilter, kind *gen.TagKindRef) bool {
	switch {
	case filter.None:
		return kind == nil
	case filter.ID != 0:
		return kind != nil && kind.Id == filter.ID
	}
	return true
}

// listMergedTags lists every node's tags joined by name; the filters apply to the joined entries, so a tag
// unused here but used on a link is not unused.
func (s *server) listMergedTags(w http.ResponseWriter, r *http.Request, query domain.TagListQuery) {
	merged, err := s.mergedTags(r)
	if err != nil {
		s.internalError(w, "Could not load tags.", err)
		return
	}
	keep := func(entry domain.VocabularyEntry[gen.Tag]) bool { return mergedTagMatches(query, entry) }
	body := gen.TagList{TotalAll: len(merged)}
	exactName := strings.TrimSpace(query.Search)
	if query.Limit > 0 && query.Cursor == "" && exactName != "" {
		for _, entry := range merged {
			if slices.Contains(entry.Names, exactName) && keep(entry) {
				exact := entry.Value
				body.Exact = &exact
				break
			}
		}
	}
	body.Items, body.Total, body.NextCursor, err = vocabularyPage(merged, keep, query.Sort, query.Cursor, query.Limit)
	if !s.checkListRead(w, err) {
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, body, s.logger)
}

// mergedTagMatches reports whether the joined entry passes query's filters, as the merged list applies them.
func mergedTagMatches(query domain.TagListQuery, entry domain.VocabularyEntry[gen.Tag]) bool {
	return entry.MatchesSearch(query.Search) && (!query.TentativeOnly || entry.Value.Tentative) &&
		(!query.UnusedOnly || entry.Count == 0) && tagKindFilterMatches(query.Kind, entry.Value.Kind)
}

// mergedTagTallies counts the joined tags of each tally filter from one read of every node's tags.
func (s *server) mergedTagTallies(r *http.Request) (domain.TagTallies, error) {
	merged, err := s.mergedTags(r)
	if err != nil {
		return domain.TagTallies{}, err
	}
	var tallies domain.TagTallies
	for _, tally := range domain.TagTallyFilters {
		for _, entry := range merged {
			if mergedTagMatches(tally.Query, entry) {
				*tally.Count(&tallies)++
			}
		}
	}
	return tallies, nil
}

// mergedTags are every node's tags joined by name, in this node's id space.
func (s *server) mergedTags(r *http.Request) ([]domain.VocabularyEntry[gen.Tag], error) {
	all, err := s.tags.ListTags(r.Context(), audienceFrom(r.Context()), domain.TagListQuery{Sort: domain.TagSortName})
	if err != nil {
		return nil, err
	}
	local := make([]gen.Tag, len(all.Items))
	for i, tag := range all.Items {
		local[i] = toAPITag(tag)
	}
	remote, err := peerVocabularies(s, r, "/api/tags", rewriteRemoteTag)
	if err != nil {
		return nil, err
	}
	return mergeVocabularies(local, remote, tagEntry, addTags), nil
}

// listMergedTagKinds lists every node's kinds joined by name in id order: this node's, then each link's others.
// A kind's tagCount counts the joined tags the merged tag list shows with that kind, so a tag both nodes hold
// counts once.
func (s *server) listMergedTagKinds(w http.ResponseWriter, r *http.Request, local []gen.TagKind) {
	remote, err := peerVocabularies(s, r, "/api/tag-kinds", rewriteRemoteTagKind)
	if err != nil {
		s.internalError(w, "Could not load tag kinds.", err)
		return
	}
	tags, err := s.mergedTags(r)
	if err != nil {
		s.internalError(w, "Could not load tag kinds.", err)
		return
	}
	counts := make(map[int64]int)
	for _, tag := range tags {
		if tag.Value.Kind != nil {
			counts[tag.Value.Kind.Id]++
		}
	}
	entry := func(kind gen.TagKind) domain.VocabularyEntry[gen.TagKind] {
		return domain.VocabularyEntry[gen.TagKind]{ID: kind.Id, Name: kind.Name}
	}
	merged := mergeVocabularies(local, remote, entry, func(local, _ gen.TagKind) gen.TagKind { return local })
	items := make([]gen.TagKind, len(merged))
	for i, kind := range merged {
		items[i] = kind.Value
		items[i].TagCount = counts[kind.Value.Id]
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, gen.TagKindList{Items: items}, s.logger)
}

// creditMerge is how one credit kind's list merges: its API value, its peer path and rewrite, and its body.
type creditMerge[T any] struct {
	path     string
	toAPI    func(domain.Credit) T
	entry    func(T) domain.VocabularyEntry[T]
	rewrite  func(*T, domain.VocabularyJoin)
	add      func(local, peer T) T
	favorite func(T) bool
	list     func(items []T, total, totalAll int, next *string) any
}

var peopleMerge = creditMerge[gen.Person]{
	path:  "/api/people",
	toAPI: toAPIPerson,
	entry: func(person gen.Person) domain.VocabularyEntry[gen.Person] {
		entry := domain.VocabularyEntry[gen.Person]{
			ID: person.Id, Name: person.Name, Provisional: person.Provisional, Count: person.VideoCount,
			CreatedAt: person.CreatedAt.Unix(), Names: creditNames(person.Names),
		}
		if person.Profile.BirthDate != nil {
			entry.BirthKey, _ = domain.BirthKey(*person.Profile.BirthDate)
		}
		return entry
	},
	rewrite: rewriteRemotePerson,
	add: func(local, peer gen.Person) gen.Person {
		local.VideoCount += peer.VideoCount
		if local.ImageRevision == nil && local.Id == peer.Id {
			local.ImageRevision = peer.ImageRevision
		}
		return local
	},
	favorite: func(person gen.Person) bool { return person.Favorite },
	list: func(items []gen.Person, total, totalAll int, next *string) any {
		return gen.PersonList{Items: items, Total: total, TotalAll: totalAll, NextCursor: next}
	},
}

var organizationsMerge = creditMerge[gen.Organization]{
	path:  "/api/organizations",
	toAPI: toAPIOrganization,
	entry: func(organization gen.Organization) domain.VocabularyEntry[gen.Organization] {
		return domain.VocabularyEntry[gen.Organization]{
			ID: organization.Id, Name: organization.Name, Count: organization.VideoCount,
			CreatedAt: organization.CreatedAt.Unix(), Names: creditNames(organization.Names),
		}
	},
	rewrite: rewriteRemoteOrganizationEntity,
	add: func(local, peer gen.Organization) gen.Organization {
		local.VideoCount += peer.VideoCount
		if local.ImageRevision == nil && local.Id == peer.Id {
			local.ImageRevision = peer.ImageRevision
		}
		return local
	},
	favorite: func(organization gen.Organization) bool { return organization.Favorite },
	list: func(items []gen.Organization, total, totalAll int, next *string) any {
		return gen.OrganizationList{Items: items, Total: total, TotalAll: totalAll, NextCursor: next}
	},
}

func creditNames(entries []gen.CreditName) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

// listMergedCredits lists every node's people or organizations joined by name. Favorites stay with each node, so
// a favorite filter keeps this node's favorites only.
func listMergedCredits[T any](s *server, w http.ResponseWriter, r *http.Request, kind domain.CreditKind, query domain.CreditQuery,
	merge creditMerge[T],
) {
	all, err := s.credits.List(r.Context(), audienceFrom(r.Context()), kind, domain.CreditQuery{Sort: domain.TagSortName})
	if err != nil {
		s.internalError(w, "Could not load the "+string(kind)+" list.", err)
		return
	}
	local := make([]T, len(all.Items))
	for i, credit := range all.Items {
		local[i] = merge.toAPI(credit)
	}
	remote, err := peerVocabularies(s, r, merge.path, merge.rewrite)
	if err != nil {
		s.internalError(w, "Could not load the "+string(kind)+" list.", err)
		return
	}
	merged := mergeVocabularies(local, remote, merge.entry, merge.add)
	keep := func(entry domain.VocabularyEntry[T]) bool {
		return entry.MatchesSearch(query.Q) && (!query.FavoriteOnly || merge.favorite(entry.Value))
	}
	totalAll := len(merged)
	items, total, next, err := vocabularyPage(merged, keep, query.Sort, query.Cursor, query.Limit)
	if !s.checkListRead(w, err) {
		return
	}
	s.writeCreditBody(w, http.StatusOK, merge.list(items, total, totalAll, next))
}

// remoteOrganizationPatch sends the parent of a forwarded organization edit as the peer's id: a remote parent
// loses the offset, and a local one goes as the peer's organization of the same name, which must exist there.
func (s *server) remoteOrganizationPatch(w http.ResponseWriter, r *http.Request) bool {
	var patch gen.CreditPatch
	raw, ok := s.readJSONBodyRaw(w, r, &patch)
	if !ok {
		return false
	}
	if patch.ParentId != nil {
		parentID, ok := s.peerOrganizationID(w, r, *patch.ParentId)
		if _, renames := forwardedDisplayName(domain.CreditOrganization, patch, raw); !ok ||
			(renames && !s.peerParentAcyclic(w, r, parentID)) {
			return false
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			s.invalidBody(w, err, "Cannot parse the JSON body.")
			return false
		}
		for key := range fields {
			if strings.EqualFold(key, "parentId") {
				delete(fields, key)
			}
		}
		fields["parentId"] = json.RawMessage(strconv.FormatInt(parentID, 10))
		var err error
		if raw, err = json.Marshal(fields); err != nil {
			s.internalError(w, "Could not forward the request to the other VVMDM.", err)
			return false
		}
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	return true
}

// peerParentAcyclic refuses parentID, an id of the link r reaches, when that link lacks it or it is the edited
// organization or one inside it there. The link checks this too, but only after a rename in the same edit has
// written the other links.
func (s *server) peerParentAcyclic(w http.ResponseWriter, r *http.Request, parentID int64) bool {
	edited, _, _ := remotePath(r.URL.EscapedPath(), "/api/organizations/")
	edited, slot := domain.FromRemoteID(edited), s.requestSlot(r)
	seen := map[int64]bool{}
	for current := parentID; !seen[current]; {
		if current == edited {
			failure, _ := workInfoFailureOf(domain.ErrCreditParentCycle)
			s.writeWorkInfoFailure(w, failure)
			return false
		}
		seen[current] = true
		var organization gen.Organization
		err := s.peerGet(r, slot, "/api/organizations/"+strconv.FormatInt(current, 10), url.Values{}, &organization)
		var refusal *peerRefusal
		switch {
		case errors.As(err, &refusal) && refusal.status == http.StatusNotFound && current == parentID:
			s.parentNotFound(w, "The parent organization was not found.")
			return false
		case errors.As(err, &refusal) && refusal.status == http.StatusNotFound:
			// An ancestor deleted meanwhile ends the chain, which then cannot reach the edited organization.
			return true
		case errors.Is(err, domain.ErrPeerUnreachable):
			s.peerUnreachable(w)
			return false
		case err != nil:
			s.internalError(w, "Could not read the organizations of the other VVMDM.", err)
			return false
		case organization.Parent == nil:
			return true
		}
		current = organization.Parent.Id
	}
	return true
}

// peerOrganizationID is the id on the link r reaches of the organization id names on the screens; among that
// link's organizations of the name of a local or another link's organization it takes the lowest id, as the join
// does, because the joined list shows a name once with the first node's id.
func (s *server) peerOrganizationID(w http.ResponseWriter, r *http.Request, id int64) (int64, bool) {
	slot := s.requestSlot(r)
	if domain.IsRemoteID(id) && domain.RemoteSlot(id) == slot {
		return domain.FromRemoteID(id), true
	}
	names, err := s.vocabularyNames(r, domain.VocabularyOrganization, []int64{id})
	if err != nil {
		s.vocabularyFailure(w, err)
		return 0, false
	}
	name, found := names[id]
	if !found {
		s.parentNotFound(w, "The parent organization was not found.")
		return 0, false
	}
	var answer gen.OrganizationList
	if err := s.peerGet(r, slot, "/api/organizations", url.Values{"q": {name}}, &answer); err != nil {
		if errors.Is(err, domain.ErrPeerUnreachable) {
			s.peerUnreachable(w)
		} else {
			s.internalError(w, "Could not read the organizations of the other VVMDM.", err)
		}
		return 0, false
	}
	var peerID int64
	for _, organization := range answer.Items {
		if organization.Name == name && (peerID == 0 || organization.Id < peerID) {
			peerID = organization.Id
		}
	}
	if peerID == 0 {
		s.parentNotFound(w, "The parent organization does not exist on the other VVMDM.")
		return 0, false
	}
	return peerID, true
}

// parentNotFound names parentId, so the screens keep the edited organization and show the reason at its parent.
func (s *server) parentNotFound(w http.ResponseWriter, message string) {
	reason, field := gen.ErrorReasonOrganizationNotFound, "parentId"
	s.writeErrorBody(w, http.StatusNotFound, gen.Error{Code: codeNotFound, Reason: &reason, Field: &field, Message: message})
}
