package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/syudead/vv/internal/domain"
)

// People and organizations share SQL with trusted table names supplied by creditTables.

type creditTables struct {
	kind domain.CreditKind
	// Entity, name/alias, external-ID and video-link tables.
	entity, names, externalIDs, links string
	// The entity reference column shared by name, external-ID and link tables.
	idColumn   string
	cursorKind string
	// Profile links, images and favorites, each keyed by idColumn.
	profileLinks, images, favorites string
	// Organizations have parent_id; people do not.
	hasParent bool
	smartRef  domain.SmartRuleRefKind
}

var creditTablesByKind = map[domain.CreditKind]creditTables{
	domain.CreditPerson: {
		kind: domain.CreditPerson, entity: "people", names: "people_names", externalIDs: "people_external_ids",
		links: "video_work_people", idColumn: "person_id", cursorKind: "people", smartRef: domain.SmartRefPerson,
		profileLinks: "people_links", images: "person_images", favorites: "person_favorites",
	},
	domain.CreditOrganization: {
		kind: domain.CreditOrganization, entity: "organizations", names: "organization_names",
		externalIDs: "organization_external_ids", links: "video_work_organizations",
		idColumn: "organization_id", cursorKind: "organizations", hasParent: true,
		profileLinks: "organization_links", images: "organization_images", favorites: "organization_favorites",
		smartRef: domain.SmartRefOrganization,
	},
}

func creditTablesFor(kind domain.CreditKind) (creditTables, error) {
	t, ok := creditTablesByKind[kind]
	if !ok {
		return creditTables{}, fmt.Errorf("unknown credit kind: %q", kind)
	}
	return t, nil
}

func (t creditTables) q(statement string) string {
	return strings.NewReplacer(
		"{entity}", t.entity, "{names}", t.names, "{ext}", t.externalIDs, "{links}", t.links, "{id}", t.idColumn,
		"{profileLinks}", t.profileLinks, "{images}", t.images, "{favorites}", t.favorites,
	).Replace(statement)
}

// profile is a method rather than a field because the codecs' writes read creditTablesByKind.
func (t creditTables) profile() profileCodec {
	if t.kind == domain.CreditPerson {
		return personProfileCodec
	}
	return organizationProfileCodec
}

// People expose a null parent in the common listed relation.
func (t creditTables) parentColumn() string {
	if t.hasParent {
		return `e.parent_id`
	}
	return `null`
}

// Only people have a birth date to sort by.
func (t creditTables) birthKeyColumn() string {
	if t.kind == domain.CreditPerson {
		return `e.birth_key`
	}
	return `null`
}

// Get returns domain.ErrNotFound for a missing entity.
func (s *CreditStore) Get(ctx context.Context, kind domain.CreditKind, id int64) (domain.Credit, error) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return domain.Credit{}, err
	}
	tx, err := s.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.Credit{}, fmt.Errorf("cannot start reading the %s: %w", kind, err)
	}
	defer func() { _ = tx.Rollback() }()
	credit, err := creditByID(ctx, tx, t, id)
	if err != nil {
		return domain.Credit{}, err
	}
	return credit, tx.Commit()
}

// Lookup returns at most one entity because external IDs are unique per kind.
func (s *CreditStore) Lookup(ctx context.Context, kind domain.CreditKind, source, value string) (domain.Credit, error) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return domain.Credit{}, err
	}
	tx, err := s.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.Credit{}, fmt.Errorf("cannot start reading the %s: %w", kind, err)
	}
	defer func() { _ = tx.Rollback() }()
	holder, found, err := externalIDHolder(ctx, tx, t, domain.ExternalID{Source: source, Value: value}, 0)
	if err != nil {
		return domain.Credit{}, err
	}
	if !found {
		return domain.Credit{}, domain.ErrNotFound
	}
	credit, err := creditByID(ctx, tx, t, holder)
	if err != nil {
		return domain.Credit{}, err
	}
	return credit, tx.Commit()
}

// Create normalizes input and validates external-ID ownership and organization parents; people ignore ParentID.
func (s *CreditStore) Create(ctx context.Context, kind domain.CreditKind, input domain.CreditInput) (domain.Credit, error) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return domain.Credit{}, err
	}
	normalized, err := domain.NormalizeCredit(kind, input)
	if err != nil {
		return domain.Credit{}, err
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return domain.Credit{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var parentID any
	if t.hasParent && normalized.ParentID != nil {
		if err := checkCreditParent(ctx, tx, t, 0, *normalized.ParentID); err != nil {
			return domain.Credit{}, err
		}
		parentID = *normalized.ParentID
	}
	if err := checkExternalIDsFree(ctx, tx, t, 0, normalized.ExternalIDs, input.ExternalIDs); err != nil {
		return domain.Credit{}, err
	}
	c := &changes{}
	id, err := insertCredit(ctx, tx, c, t, normalized, parentID)
	if err != nil {
		return domain.Credit{}, err
	}
	credit, err := creditByID(ctx, tx, t, id)
	if err != nil {
		return domain.Credit{}, err
	}
	if err := s.db.commitEvents(ctx, tx, c.with()...); err != nil {
		return domain.Credit{}, fmt.Errorf("cannot create the %s: %w", kind, err)
	}
	return credit, nil
}

// The caller must normalize input and validate external-ID availability and parent existence.
func insertCredit(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, input domain.CreditInput, parentID any) (int64, error) {
	statement := `insert into {entity} (created_at) values (?)`
	args := []any{time.Now().Unix()}
	if t.hasParent {
		statement = `insert into {entity} (created_at, parent_id) values (?, ?)`
		args = append(args, parentID)
	}
	res, err := tx.ExecContext(ctx, t.q(statement), args...)
	if err != nil {
		return 0, fmt.Errorf("cannot create the %s: %w", t.kind, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("cannot create the %s: %w", t.kind, err)
	}
	if err := writeCreditNames(ctx, tx, t, id, input.Names); err != nil {
		return 0, err
	}
	if err := writeCreditExternalIDs(ctx, tx, t, id, input.ExternalIDs); err != nil {
		return 0, err
	}
	if t.profile().set(input) {
		if err := t.profile().write(ctx, tx, id, input); err != nil {
			return 0, err
		}
	}
	return id, recordRecordActivity(ctx, tx, c, domain.ActivityRecordCreate, t.activitySubject(), "", id)
}

// Update replaces supplied fields and whole lists, validates the merged input and rejects parent cycles; unchanged values are not written.
func (s *CreditStore) Update(ctx context.Context, kind domain.CreditKind, id int64, patch domain.CreditPatch) (domain.Credit, error) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return domain.Credit{}, err
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return domain.Credit{}, err
	}
	defer func() { _ = tx.Rollback() }()

	c := &changes{}
	current, updated, changed, err := updateCreditInTx(ctx, tx, c, t, id, patch)
	if err != nil {
		return domain.Credit{}, err
	}
	if !changed.any() {
		return current, tx.Commit()
	}
	// Smart-folder notices and collection values depend on names and links, not on profiles.
	if err := s.db.commitMatchChangeIf(ctx, tx, changed.matched(), c.with()...); err != nil {
		return domain.Credit{}, fmt.Errorf("cannot update the %s: %w", kind, err)
	}
	return updated, nil
}

// updateCreditInTx applies patch to entity id and reads it before and after; unchanged values are not written.
func updateCreditInTx(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, id int64, patch domain.CreditPatch) (
	current, updated domain.Credit, changed creditChangeSet, err error,
) {
	if current, err = creditByID(ctx, tx, t, id); err != nil {
		return domain.Credit{}, domain.Credit{}, creditChangeSet{}, err
	}
	next, err := domain.PatchCredit(current, patch)
	if err != nil {
		return domain.Credit{}, domain.Credit{}, creditChangeSet{}, err
	}
	if changed = creditChanges(t, current, next); !changed.any() {
		return current, current, changed, nil
	}
	if err := applyCreditChanges(ctx, tx, t, id, next, patch, changed); err != nil {
		return domain.Credit{}, domain.Credit{}, creditChangeSet{}, err
	}
	if updated, err = creditByID(ctx, tx, t, id); err != nil {
		return domain.Credit{}, domain.Credit{}, creditChangeSet{}, err
	}
	kind, detail := domain.ActivityRecordEdit, ""
	if current.Name != updated.Name {
		kind, detail = domain.ActivityRecordRename, current.Name
	}
	return current, updated, changed, recordRecordActivity(ctx, tx, c, kind, t.activitySubject(), detail, id)
}

type creditChangeSet struct {
	names, externalIDs, parent, profile bool
}

func (c creditChangeSet) any() bool { return c.matched() || c.profile }

// matched reports changes that can alter smart-folder matches.
func (c creditChangeSet) matched() bool { return c.names || c.externalIDs || c.parent }

// Compare names in the owner's order and external IDs in read order; people have no parent to compare.
func creditChanges(t creditTables, current domain.Credit, next domain.CreditInput) creditChangeSet {
	externalIDs := slices.Clone(next.ExternalIDs)
	domain.SortExternalIDs(externalIDs)
	var changes creditChangeSet
	changes.names = !slices.Equal(current.Names, next.Names)
	changes.externalIDs = !slices.Equal(current.ExternalIDs, externalIDs)
	if t.hasParent {
		var currentParent int64
		if current.Parent != nil {
			currentParent = current.Parent.ID
		}
		var nextParent int64
		if next.ParentID != nil {
			nextParent = *next.ParentID
		}
		changes.parent = currentParent != nextParent
	}
	changes.profile = t.profile().differs(current, next)
	return changes
}

func applyCreditChanges(ctx context.Context, tx *sql.Tx, t creditTables, id int64, next domain.CreditInput,
	patch domain.CreditPatch, changes creditChangeSet,
) error {
	if changes.externalIDs {
		if err := checkExternalIDsFree(ctx, tx, t, id, next.ExternalIDs, *patch.ExternalIDs); err != nil {
			return err
		}
	}
	if changes.parent {
		var parentID any
		if next.ParentID != nil {
			if err := checkCreditParent(ctx, tx, t, id, *next.ParentID); err != nil {
				return err
			}
			parentID = *next.ParentID
		}
		if _, err := tx.ExecContext(ctx, t.q(`update {entity} set parent_id = ? where id = ?`), parentID, id); err != nil {
			return fmt.Errorf("cannot change the parent of %s %d: %w", t.kind, id, err)
		}
	}
	if changes.names {
		if _, err := tx.ExecContext(ctx, t.q(`delete from {names} where {id} = ?`), id); err != nil {
			return fmt.Errorf("cannot replace the names of %s %d: %w", t.kind, id, err)
		}
		if err := writeCreditNames(ctx, tx, t, id, next.Names); err != nil {
			return err
		}
	}
	if changes.externalIDs {
		if _, err := tx.ExecContext(ctx, t.q(`delete from {ext} where {id} = ?`), id); err != nil {
			return fmt.Errorf("cannot replace the external IDs of %s %d: %w", t.kind, id, err)
		}
		if err := writeCreditExternalIDs(ctx, tx, t, id, next.ExternalIDs); err != nil {
			return err
		}
	}
	if changes.profile {
		return t.profile().write(ctx, tx, id, next)
	}
	return nil
}

// Delete cascades names, IDs and links, clears child parents, compacts affected link positions, and deletes a
// person's face data.
func (s *CreditStore) Delete(ctx context.Context, kind domain.CreditKind, id int64) error {
	t, err := creditTablesFor(kind)
	if err != nil {
		return err
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	c := &changes{}
	if err := deleteCreditInTx(ctx, tx, c, t, id); err != nil {
		return err
	}
	if err := s.db.commitMatchChange(ctx, tx, c.with()...); err != nil {
		return fmt.Errorf("cannot delete %s %d: %w", kind, id, err)
	}
	return nil
}

func deleteCreditInTx(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, id int64) error {
	existing, err := existingCreditIDs(ctx, tx, t, []int64{id})
	if err != nil {
		return err
	}
	if !existing[id] {
		return domain.ErrNotFound
	}
	affected, err := creditLinkLists(ctx, tx, t, []int64{id})
	if err != nil {
		return err
	}
	if err := recordRecordActivity(ctx, tx, c, domain.ActivityRecordDelete, t.activitySubject(), "", id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, t.q(`delete from {entity} where id = ?`), id); err != nil {
		return fmt.Errorf("cannot delete %s %d: %w", t.kind, id, err)
	}
	return renumberCreditLinks(ctx, tx, t, affected)
}

// Merge transfers links, names, external IDs, and children and fills empty profile fields and a missing image atomically; reject self-merges, parent cycles and merged limits.
func (s *CreditStore) Merge(ctx context.Context, kind domain.CreditKind, targetID int64, sourceIDs []int64) (domain.CreditMergeOutcome, error) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return domain.CreditMergeOutcome{}, err
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return domain.CreditMergeOutcome{}, err
	}
	defer func() { _ = tx.Rollback() }()

	c := &changes{}
	outcome, err := mergeCreditsInTx(ctx, tx, c, t, targetID, sourceIDs)
	if err != nil {
		return domain.CreditMergeOutcome{}, err
	}
	if err := s.db.commitMatchChange(ctx, tx, c.with()...); err != nil {
		return domain.CreditMergeOutcome{}, fmt.Errorf("cannot merge into %s %d: %w", kind, targetID, err)
	}
	return outcome, nil
}

// mergeCreditsInTx performs Merge inside tx and reads the merged target; the caller commits as a match change.
func mergeCreditsInTx(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, targetID int64, sourceIDs []int64) (domain.CreditMergeOutcome, error) {
	merged, notFound, err := mergeSources(ctx, tx, t, targetID, sourceIDs)
	if err != nil {
		return domain.CreditMergeOutcome{}, err
	}
	if len(merged) > 0 {
		names, err := recordNames(ctx, tx, t.activitySubject(), merged)
		if err != nil {
			return domain.CreditMergeOutcome{}, err
		}
		if err := mergeCreditsInto(ctx, tx, t, targetID, merged); err != nil {
			return domain.CreditMergeOutcome{}, err
		}
		if err := checkMergedCreditLimits(ctx, tx, t, targetID); err != nil {
			return domain.CreditMergeOutcome{}, err
		}
		if err := recordRecordActivity(ctx, tx, c, domain.ActivityRecordMerge, t.activitySubject(), names, targetID); err != nil {
			return domain.CreditMergeOutcome{}, err
		}
	}
	credit, err := creditByID(ctx, tx, t, targetID)
	if err != nil {
		return domain.CreditMergeOutcome{}, err
	}
	return domain.CreditMergeOutcome{Credit: credit, NotFoundIDs: notFound}, nil
}

// Validate the target, self-merges and parent cycles; deduplicate sources in input order and report missing IDs.
func mergeSources(ctx context.Context, tx *sql.Tx, t creditTables, targetID int64, sourceIDs []int64) ([]int64, []int64, error) {
	unique := uniqueTagIDs(sourceIDs)
	existing, err := existingCreditIDs(ctx, tx, t, append([]int64{targetID}, unique...))
	if err != nil {
		return nil, nil, err
	}
	if !existing[targetID] {
		return nil, nil, domain.ErrNotFound
	}
	if slices.Contains(unique, targetID) {
		return nil, nil, domain.ErrMergeSameCredit
	}
	notFound := []int64{}
	merged := make([]int64, 0, len(unique))
	for _, id := range unique {
		if existing[id] {
			merged = append(merged, id)
		} else {
			notFound = append(notFound, id)
		}
	}
	if t.hasParent && len(merged) > 0 {
		ancestors, err := organizationAncestors(ctx, tx, targetID)
		if err != nil {
			return nil, nil, err
		}
		for _, id := range merged {
			if ancestors[id] {
				return nil, nil, domain.ErrCreditParentCycle
			}
		}
	}
	return merged, notFound, nil
}

// Use a fixed number of statements regardless of source count, excluding position compaction.
func mergeCreditsInto(ctx context.Context, tx *sql.Tx, t creditTables, targetID int64, sourceIDs []int64) error {
	encoded, err := json.Marshal(sourceIDs)
	if err != nil {
		return fmt.Errorf("cannot build %s ids: %w", t.kind, err)
	}
	if err := fillMergedProfile(ctx, tx, t, targetID, sourceIDs); err != nil {
		return err
	}
	if err := fillMergedImage(ctx, tx, t, targetID, sourceIDs); err != nil {
		return err
	}
	if err := mergeFavorites(ctx, tx, t, targetID, string(encoded)); err != nil {
		return err
	}
	affected, err := creditLinkLists(ctx, tx, t, sourceIDs)
	if err != nil {
		return err
	}
	statements := []struct{ what, statement string }{
		// Preserve link positions; uniqueness leaves conflicting source rows for the following delete.
		{"move the links", `update or ignore {links} set {id} = ?1 where {id} in (select value from json_each(?2))`},
		{"drop the links", `delete from {links} where {id} in (select value from json_each(?2))`},
		// Append each source's names after the target's in source order, each spelling once; a target without names
		// therefore takes the first named source's display name.
		{"append the names", mergedNamesStatement},
		// External IDs are unique per kind, so the target cannot already own a source ID.
		{"move the external IDs", `update {ext} set {id} = ?1 where {id} in (select value from json_each(?2))`},
	}
	if t.hasParent {
		statements = append(statements, struct{ what, statement string }{
			"move the children", `update organizations set parent_id = ?1 where parent_id in (select value from json_each(?2))`,
		})
	}
	statements = append(statements, struct{ what, statement string }{
		"delete the sources", `delete from {entity} where id in (select value from json_each(?2))`,
	})
	for _, s := range statements {
		if _, err := tx.ExecContext(ctx, t.q(s.statement), targetID, string(encoded)); err != nil {
			return fmt.Errorf("cannot %s to %s %d: %w", s.what, t.kind, targetID, err)
		}
	}
	if err := renumberCreditLinks(ctx, tx, t, affected); err != nil {
		return err
	}
	return rewriteSmartRuleRefs(ctx, tx, t.smartRef, targetID, sourceIDs)
}

// mergedNamesStatement takes the target as ?1 and the source ids as the JSON array ?2.
const mergedNamesStatement = `with sources as (
		select n.name, n.language, n.search_key, n.sort_key, n.search_version, s.key as source, n.position,
		       row_number() over (partition by n.name order by s.key, n.position) as copy
		  from json_each(?2) s join {names} n on n.{id} = s.value
		 where n.name not in (select name from {names} where {id} = ?1)
	), base as (
		select coalesce(max(position) + 1, 0) as next from {names} where {id} = ?1
	)
	insert into {names} ({id}, name, position, language, search_key, sort_key, search_version)
	select ?1, name, base.next + row_number() over (order by source, position) - 1, language, search_key, sort_key,
	       search_version
	  from sources, base
	 where copy = 1`

// Reject merged limits before commit so the caller can roll back the entire merge.
func checkMergedCreditLimits(ctx context.Context, tx *sql.Tx, t creditTables, targetID int64) error {
	var names, externalIDs int
	if err := tx.QueryRowContext(ctx, t.q(`select
		(select count(*) from {names} where {id} = ?1),
		(select count(*) from {ext} where {id} = ?1)`), targetID).Scan(&names, &externalIDs); err != nil {
		return fmt.Errorf("cannot count the names of %s %d: %w", t.kind, targetID, err)
	}
	if names > domain.CreditNamesMaxCount {
		return &domain.InvalidWorkInfoError{Field: "names", Problem: domain.WorkInfoTooMany, Limit: domain.CreditNamesMaxCount}
	}
	if externalIDs > domain.ExternalIDsMaxCount {
		return &domain.InvalidWorkInfoError{Field: "externalIds", Problem: domain.WorkInfoTooMany, Limit: domain.ExternalIDsMaxCount}
	}
	return nil
}

func existingCreditIDs(ctx context.Context, tx *sql.Tx, t creditTables, ids []int64) (map[int64]bool, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("cannot build %s ids: %w", t.kind, err)
	}
	rows, err := tx.QueryContext(ctx, t.q(`select id from {entity} where id in (select value from json_each(?))`), string(encoded))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s ids: %w", t.kind, err)
	}
	defer func() { _ = rows.Close() }()
	existing := make(map[int64]bool, len(ids))
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("cannot read %s ids: %w", t.kind, err)
		}
		existing[id] = true
	}
	return existing, rows.Err()
}

// Stop at previously visited parents defensively, although stored hierarchies must be acyclic.
func organizationAncestors(ctx context.Context, tx *sql.Tx, id int64) (map[int64]bool, error) {
	ancestors := map[int64]bool{}
	current := id
	for {
		var parent sql.NullInt64
		err := tx.QueryRowContext(ctx, `select parent_id from organizations where id = ?`, current).Scan(&parent)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !parent.Valid) {
			return ancestors, nil
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read the parent of organization %d: %w", current, err)
		}
		if parent.Int64 == id || ancestors[parent.Int64] {
			return ancestors, nil
		}
		ancestors[parent.Int64] = true
		current = parent.Int64
	}
}

// Reject missing parents and any parent chain that reaches the child itself.
func checkCreditParent(ctx context.Context, tx *sql.Tx, t creditTables, id, parentID int64) error {
	existing, err := existingCreditIDs(ctx, tx, t, []int64{parentID})
	if err != nil {
		return err
	}
	if !existing[parentID] {
		return &domain.CreditNotFoundError{Kind: t.kind, ID: parentID, Field: "parentId"}
	}
	if id == 0 {
		return nil
	}
	if parentID == id {
		return domain.ErrCreditParentCycle
	}
	ancestors, err := organizationAncestors(ctx, tx, parentID)
	if err != nil {
		return err
	}
	if ancestors[id] {
		return domain.ErrCreditParentCycle
	}
	return nil
}

func externalIDHolder(ctx context.Context, tx *sql.Tx, t creditTables, id domain.ExternalID, exceptID int64) (int64, bool, error) {
	var holder int64
	err := tx.QueryRowContext(ctx, t.q(`select {id} from {ext} where source = ? and value = ? and {id} <> ?`),
		id.Source, id.Value, exceptID).Scan(&holder)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("cannot look up the external ID of a %s: %w", t.kind, err)
	}
	return holder, true, nil
}

// Report conflicts at the index in the caller's original external-ID list.
func checkExternalIDsFree(ctx context.Context, tx *sql.Tx, t creditTables, selfID int64, normalized, raw []domain.ExternalID) error {
	for _, id := range normalized {
		holder, found, err := externalIDHolder(ctx, tx, t, id, selfID)
		if err != nil {
			return err
		}
		if found {
			return &domain.CreditExternalIDTakenError{
				Kind: t.kind, Field: fmt.Sprintf("externalIds[%d]", domain.ExternalIDIndex(raw, id)), HolderID: holder,
			}
		}
	}
	return nil
}

// writeCreditNames numbers names from 0 in the given order; the caller removes the entity's previous names first.
func writeCreditNames(ctx context.Context, tx *sql.Tx, t creditTables, id int64, names []domain.CreditName) error {
	statement := t.q(`insert into {names} ({id}, name, position, language, search_key, sort_key, search_version)
		values (?, ?, ?, ?, ?, ?, ?)`)
	for position, name := range names {
		var language any
		if name.Language != "" {
			language = name.Language
		}
		if _, err := tx.ExecContext(ctx, statement, id, name.Name, position, language,
			domain.FoldForMatch(name.Name), domain.NaturalSortKey(name.Name), domain.SearchKeyVersion); err != nil {
			return fmt.Errorf("cannot save the names of %s %d: %w", t.kind, id, err)
		}
	}
	return nil
}

func writeCreditExternalIDs(ctx context.Context, tx *sql.Tx, t creditTables, id int64, ids []domain.ExternalID) error {
	statement := t.q(`insert into {ext} ({id}, source, value) values (?, ?, ?)`)
	for _, external := range ids {
		if _, err := tx.ExecContext(ctx, statement, id, external.Source, external.Value); err != nil {
			return fmt.Errorf("cannot save the external IDs of %s %d: %w", t.kind, id, err)
		}
	}
	return nil
}

type creditLinkList struct {
	contentKey, role string
}

// Return link lists requiring compaction after deletion or merge.
func creditLinkLists(ctx context.Context, tx *sql.Tx, t creditTables, ids []int64) ([]creditLinkList, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("cannot build %s ids: %w", t.kind, err)
	}
	rows, err := tx.QueryContext(ctx, t.q(`select distinct content_key, role from {links}
		where {id} in (select value from json_each(?))`), string(encoded))
	if err != nil {
		return nil, fmt.Errorf("cannot read the links of a %s: %w", t.kind, err)
	}
	defer func() { _ = rows.Close() }()
	var lists []creditLinkList
	for rows.Next() {
		var list creditLinkList
		if err := rows.Scan(&list.contentKey, &list.role); err != nil {
			return nil, fmt.Errorf("cannot read the links of a %s: %w", t.kind, err)
		}
		lists = append(lists, list)
	}
	return lists, rows.Err()
}

// Compact positions in ascending order after reading them all; each destination is already free, avoiding primary-key collisions.
func renumberCreditLinks(ctx context.Context, tx *sql.Tx, t creditTables, lists []creditLinkList) error {
	update := t.q(`update {links} set position = ? where content_key = ? and role = ? and position = ?`)
	for _, list := range lists {
		positions, err := creditLinkPositions(ctx, tx, t, list)
		if err != nil {
			return err
		}
		for i, position := range positions {
			if position == i {
				continue
			}
			if _, err := tx.ExecContext(ctx, update, i, list.contentKey, list.role, position); err != nil {
				return fmt.Errorf("cannot renumber the links of a %s: %w", t.kind, err)
			}
		}
	}
	return nil
}

func creditLinkPositions(ctx context.Context, tx *sql.Tx, t creditTables, list creditLinkList) ([]int, error) {
	rows, err := tx.QueryContext(ctx, t.q(`select position from {links} where content_key = ? and role = ? order by position`),
		list.contentKey, list.role)
	if err != nil {
		return nil, fmt.Errorf("cannot read the links of a %s: %w", t.kind, err)
	}
	defer func() { _ = rows.Close() }()
	var positions []int
	for rows.Next() {
		var position int
		if err := rows.Scan(&position); err != nil {
			return nil, fmt.Errorf("cannot read the links of a %s: %w", t.kind, err)
		}
		positions = append(positions, position)
	}
	return positions, rows.Err()
}

// RefreshSearchKeys upgrades credit name and work-code keys at startup after tag keys are refreshed.
func (s *CreditStore) RefreshSearchKeys(ctx context.Context) (int, error) {
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	refreshed := 0
	for _, kind := range []domain.CreditKind{domain.CreditPerson, domain.CreditOrganization} {
		n, err := refreshCreditNameKeys(ctx, tx, creditTablesByKind[kind])
		if err != nil {
			return 0, err
		}
		refreshed += n
	}
	n, err := refreshWorkInfoCodeKeys(ctx, tx)
	if err != nil {
		return 0, err
	}
	refreshed += n
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("cannot save the credit search keys: %w", err)
	}
	return refreshed, nil
}

type staleKeyRow struct {
	id    any
	value string
}

func staleKeyRows(ctx context.Context, tx *sql.Tx, query string) ([]staleKeyRow, error) {
	rows, err := tx.QueryContext(ctx, query, domain.SearchKeyVersion)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var stale []staleKeyRow
	for rows.Next() {
		var row staleKeyRow
		if err := rows.Scan(&row.id, &row.value); err != nil {
			return nil, err
		}
		stale = append(stale, row)
	}
	return stale, rows.Err()
}

func refreshCreditNameKeys(ctx context.Context, tx *sql.Tx, t creditTables) (int, error) {
	stale, err := staleKeyRows(ctx, tx, t.q(`select {id}, name from {names} where search_version < ?`))
	if err != nil {
		return 0, fmt.Errorf("cannot read the names of %s entities: %w", t.kind, err)
	}
	update := t.q(`update {names} set search_key = ?, sort_key = ?, search_version = ? where {id} = ? and name = ?`)
	for _, row := range stale {
		if _, err := tx.ExecContext(ctx, update, domain.FoldForMatch(row.value), domain.NaturalSortKey(row.value),
			domain.SearchKeyVersion, row.id, row.value); err != nil {
			return 0, fmt.Errorf("cannot save the search key of a %s name: %w", t.kind, err)
		}
	}
	return len(stale), nil
}

func refreshWorkInfoCodeKeys(ctx context.Context, tx *sql.Tx) (int, error) {
	stale, err := staleKeyRows(ctx, tx,
		`select content_key, coalesce(code, '') from video_work_info where search_version < ?`)
	if err != nil {
		return 0, fmt.Errorf("cannot read the work information codes: %w", err)
	}
	for _, row := range stale {
		if _, err := tx.ExecContext(ctx,
			`update video_work_info set code_key = ?, search_version = ? where content_key = ?`,
			domain.FoldForMatch(row.value), domain.SearchKeyVersion, row.id); err != nil {
			return 0, fmt.Errorf("cannot save the code key of the work information: %w", err)
		}
	}
	return len(stale), nil
}
