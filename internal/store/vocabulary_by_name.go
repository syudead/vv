package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/syudead/vv/internal/domain"
)

// LookupTagName is the tag holding the normalized name as its canonical name or a synonym.
func (s *TagStore) LookupTagName(ctx context.Context, normalized string) (domain.TagRef, bool, error) {
	lookup, found, err := lookupTagName(ctx, s.read, normalized)
	return lookup.ref(), found, err
}

// TagNames are the canonical names of the existing tags among ids.
func (s *TagStore) TagNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return canonicalNames(ctx, s.read, `select tag_id, name from tag_names
		 where canonical = 1 and tag_id in (select value from json_each(?))`, ids)
}

// Names are the display names of the existing entries of kind among ids; a provisional person has none.
func (s *CreditStore) Names(ctx context.Context, kind domain.CreditKind, ids []int64) (map[int64]string, error) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return nil, err
	}
	return canonicalNames(ctx, s.read, t.q(`select {id}, name from {names}
		 where position = 0 and {id} in (select value from json_each(?))`), ids)
}

// SharedNames are the display names of ids that an entry of kind outside ids also displays.
func (s *CreditStore) SharedNames(ctx context.Context, kind domain.CreditKind, ids []int64) ([]string, error) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return nil, err
	}
	names, err := canonicalNames(ctx, s.read, t.q(`select n.{id}, n.name from {names} n
		 where n.position = 0 and n.{id} in (select value from json_each(?1)) and exists (
		   select 1 from {names} other where other.name = n.name and other.position = 0
		   and other.{id} not in (select value from json_each(?1)))`), ids)
	return slices.Collect(maps.Values(names)), err
}

func canonicalNames(ctx context.Context, db *sql.DB, query string, ids []int64) (map[int64]string, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("cannot build ids: %w", err)
	}
	rows, err := db.QueryContext(ctx, query, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("cannot read the names: %w", err)
	}
	defer func() { _ = rows.Close() }()
	names := make(map[int64]string, len(ids))
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("cannot read the names: %w", err)
		}
		names[id] = name
	}
	return names, rows.Err()
}

// ApplyTagByName applies change to the tag of each canonical name in one transaction. A missing name changes
// nothing; a new name any tag holds is a *domain.TagNameConflict.
func (s *TagStore) ApplyTagByName(ctx context.Context, change domain.VocabularyChange) (domain.VocabularyOutcome, error) {
	return applyByName(ctx, s.sql, s.db, change, map[domain.VocabularyAction]byNameAction{
		domain.VocabularyRename: tagByName(func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, error) {
			return renameTagByName(ctx, tx, c, change.Name, change.NewName)
		}),
		domain.VocabularyPromote: tagByName(func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, error) {
			return promoteTagByName(ctx, tx, c, change.Name, change.NewName)
		}),
		domain.VocabularyDelete: tagByName(func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, error) {
			return deleteTagByName(ctx, tx, c, change.Name)
		}),
		domain.VocabularyMerge: tagByName(func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, error) {
			return mergeTagsByName(ctx, tx, c, change.Into, change.Sources)
		}),
	})
}

// tagByName adapts a tag action to byNameAction; a commit of any tag action changes the tag list.
func tagByName(
	apply func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, error),
) byNameAction {
	return func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, []domain.Event, error) {
		outcome, err := apply(ctx, tx, c, change)
		return outcome, []domain.Event{domain.TagsChanged{}}, err
	}
}

// byNameAction applies one action by name inside tx and returns the events its commit publishes.
type byNameAction func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, []domain.Event, error)

// applyByName runs the action of change in one transaction, committed as a match change only when it changed
// anything.
func applyByName(ctx context.Context, writer *sql.DB, db *DB, change domain.VocabularyChange,
	actions map[domain.VocabularyAction]byNameAction,
) (domain.VocabularyOutcome, error) {
	action, ok := actions[change.Action]
	if !ok {
		return domain.VocabularyOutcome{}, fmt.Errorf("unknown vocabulary action: %q", change.Action)
	}
	tx, err := writer.BeginTx(ctx, nil)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	defer func() { _ = tx.Rollback() }()
	c := &changes{}
	outcome, events, err := action(ctx, tx, c, change)
	if err != nil || !outcome.Changed {
		return outcome, err
	}
	if err := db.commitMatchChange(ctx, tx, c.with(events...)...); err != nil {
		return domain.VocabularyOutcome{}, fmt.Errorf("cannot apply the %s change: %w", change.Kind, err)
	}
	return outcome, nil
}

// canonicalTagIDByName is the tag whose canonical name is name; a synonym or a name breaking the rule names none.
func canonicalTagIDByName(ctx context.Context, tx *sql.Tx, name string) (int64, bool, error) {
	normalized, err := domain.NormalizeTagName(name)
	if err != nil {
		return 0, false, nil
	}
	lookup, found, err := lookupTagName(ctx, tx, normalized)
	if err != nil || !found || !lookup.isCanonical {
		return 0, false, err
	}
	return lookup.tagID, true, nil
}

func renameTagByName(ctx context.Context, tx *sql.Tx, c *changes, name, newName string) (domain.VocabularyOutcome, error) {
	normalized, err := domain.NormalizeTagName(newName)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	id, found, err := canonicalTagIDByName(ctx, tx, name)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	if !found {
		// The caller renames its own tag next, so a new name held here is refused even when name is absent.
		holder, taken, err := lookupTagName(ctx, tx, normalized)
		if err == nil && taken {
			err = &domain.TagNameConflict{Tag: holder.ref()}
		}
		return domain.VocabularyOutcome{}, err
	}
	changed, err := renameTagInTx(ctx, tx, c, id, normalized)
	return domain.VocabularyOutcome{Changed: changed}, err
}

// promoteTagByName makes newName the canonical name of the tag named name and keeps name as its synonym, as the
// local promote does; the nodes may hold different synonyms, so newName is added when the tag lacks it. A tag
// named newName that already holds name, an earlier promote applied here, changes nothing.
func promoteTagByName(ctx context.Context, tx *sql.Tx, c *changes, name, newName string) (domain.VocabularyOutcome, error) {
	normalized, err := domain.NormalizeTagName(newName)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	holder, held, err := lookupTagName(ctx, tx, normalized)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	id, found, err := canonicalTagIDByName(ctx, tx, name)
	switch {
	case err != nil:
		return domain.VocabularyOutcome{}, err
	case !found:
		return domain.VocabularyOutcome{}, refuseHeldUnlessPromoted(ctx, tx, holder, held, name)
	case held && holder.tagID == id && holder.isCanonical:
		return domain.VocabularyOutcome{}, nil
	case held && holder.tagID != id:
		return domain.VocabularyOutcome{}, &domain.TagNameConflict{Tag: holder.ref()}
	case !held:
		if err := insertTagName(ctx, tx, normalized, id, false); err != nil {
			return domain.VocabularyOutcome{}, err
		}
	}
	return domain.VocabularyOutcome{Changed: true}, promoteSynonymInTx(ctx, tx, c, id, normalized)
}

// refuseHeldUnlessPromoted answers a *domain.TagNameConflict when a tag holds the new name, since the caller
// promotes its own tag next, unless that tag has it as its canonical name and name as a synonym: an earlier promote
// applied here.
func refuseHeldUnlessPromoted(ctx context.Context, tx *sql.Tx, holder nameLookup, held bool, name string) error {
	if !held {
		return nil
	}
	if normalized, err := domain.NormalizeTagName(name); err == nil && holder.isCanonical {
		old, found, err := lookupTagName(ctx, tx, normalized)
		if err != nil || (found && !old.isCanonical && old.tagID == holder.tagID) {
			return err
		}
	}
	return &domain.TagNameConflict{Tag: holder.ref()}
}

func deleteTagByName(ctx context.Context, tx *sql.Tx, c *changes, name string) (domain.VocabularyOutcome, error) {
	id, found, err := canonicalTagIDByName(ctx, tx, name)
	if err != nil || !found {
		return domain.VocabularyOutcome{}, err
	}
	return domain.VocabularyOutcome{Changed: true}, deleteTagsByIDs(ctx, tx, c, []int64{id})
}

// mergeTagsByName creates into, or takes the tag holding it, only when one of sources exists.
func mergeTagsByName(ctx context.Context, tx *sql.Tx, c *changes, into string, sources []string) (domain.VocabularyOutcome, error) {
	normalized, err := domain.NormalizeTagName(into)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	ids, skipped, err := idsByName(sources, func(name string) (int64, bool, error) { return canonicalTagIDByName(ctx, tx, name) })
	if err != nil || len(ids) == 0 {
		return domain.VocabularyOutcome{Skipped: skipped}, err
	}
	target, created, err := findOrCreateTag(ctx, tx, normalized)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	ids = slices.DeleteFunc(ids, func(id int64) bool { return id == target.ID })
	if len(ids) > 0 {
		if err := mergeTagsInto(ctx, tx, c, target.ID, ids); err != nil {
			return domain.VocabularyOutcome{}, err
		}
	}
	return domain.VocabularyOutcome{Changed: created || len(ids) > 0, Skipped: skipped}, nil
}

// idsByName resolves names in order, leaving out repeated ids and returning the names that name nothing.
func idsByName(names []string, resolve func(string) (int64, bool, error)) (ids []int64, skipped []string, err error) {
	skipped = []string{}
	for _, name := range names {
		id, found, err := resolve(name)
		switch {
		case err != nil:
			return nil, nil, err
		case !found:
			skipped = append(skipped, name)
		case !slices.Contains(ids, id):
			ids = append(ids, id)
		}
	}
	return ids, skipped, nil
}

// ApplyByName applies change to the entry of kind with each display name in one transaction; a name several
// entries hold does not tell which one the other node means, so it changes nothing. A new name another entry holds is a
// *domain.CreditNameConflict.
func (s *CreditStore) ApplyByName(ctx context.Context, kind domain.CreditKind, change domain.VocabularyChange) (
	domain.VocabularyOutcome, error,
) {
	t, err := creditTablesFor(kind)
	if err != nil {
		return domain.VocabularyOutcome{}, err
	}
	return applyByName(ctx, s.sql, s.db, change, map[domain.VocabularyAction]byNameAction{
		domain.VocabularyRename: func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, []domain.Event, error) {
			return renameCreditByName(ctx, tx, c, t, change.Name, change.NewName)
		},
		domain.VocabularyDelete: func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, []domain.Event, error) {
			outcome, err := deleteCreditByName(ctx, tx, c, t, change.Name)
			return outcome, nil, err
		},
		domain.VocabularyMerge: func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, []domain.Event, error) {
			return mergeCreditsByName(ctx, tx, c, t, change.Into, change.Sources)
		},
		domain.VocabularyUnname: func(ctx context.Context, tx *sql.Tx, c *changes, change domain.VocabularyChange) (domain.VocabularyOutcome, []domain.Event, error) {
			return unnameCreditByName(ctx, tx, c, t, change.Name)
		},
	})
}

// creditIDByName is the lowest id of kind whose display name is name after normalization.
func creditIDByName(ctx context.Context, tx *sql.Tx, t creditTables, name string) (int64, bool, error) {
	normalized, err := domain.NormalizeCreditName(name)
	if err != nil {
		return 0, false, nil
	}
	var id int64
	err = tx.QueryRowContext(ctx, t.q(`select min({id}) from {names} where name = ? and position = 0 having count(*) > 0`),
		normalized).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("cannot look up the %s by name: %w", t.kind, err)
	}
	return id, true, nil
}

// soleCreditIDByName is the id of kind whose display name is name, not found when several entries hold it.
func soleCreditIDByName(ctx context.Context, tx *sql.Tx, t creditTables, name string) (int64, bool, error) {
	id, found, err := creditIDByName(ctx, tx, t, name)
	if err != nil || !found {
		return 0, false, err
	}
	var shared bool
	err = tx.QueryRowContext(ctx, t.q(`select exists (select 1 from {names} n join {names} other
		 on other.name = n.name and other.position = 0 and other.{id} <> n.{id}
		 where n.position = 0 and n.{id} = ?)`), id).Scan(&shared)
	if err != nil {
		return 0, false, fmt.Errorf("cannot look up the %s by name: %w", t.kind, err)
	}
	return id, !shared, nil
}

func renameCreditByName(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, name, newName string) (
	domain.VocabularyOutcome, []domain.Event, error,
) {
	normalized, err := domain.NormalizeCreditName(newName)
	if err != nil {
		return domain.VocabularyOutcome{}, nil, err
	}
	id, found, err := soleCreditIDByName(ctx, tx, t, name)
	if err != nil {
		return domain.VocabularyOutcome{}, nil, err
	}
	// The caller renames its own entry next, so a new name held here is refused even when name is absent.
	holder, taken, err := creditIDByName(ctx, tx, t, normalized)
	switch {
	case err != nil:
		return domain.VocabularyOutcome{}, nil, err
	case taken && (!found || holder != id):
		return domain.VocabularyOutcome{}, nil, &domain.CreditNameConflict{Kind: t.kind, Name: normalized}
	case !found:
		return domain.VocabularyOutcome{}, nil, nil
	}
	return patchCreditByName(ctx, tx, c, t, id, domain.CreditPatch{Name: &normalized})
}

// unnameCreditByName empties the names of the entry of name, which the domain rule allows for a person only.
func unnameCreditByName(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, name string) (
	domain.VocabularyOutcome, []domain.Event, error,
) {
	id, found, err := soleCreditIDByName(ctx, tx, t, name)
	if err != nil || !found {
		return domain.VocabularyOutcome{}, nil, err
	}
	return patchCreditByName(ctx, tx, c, t, id, domain.CreditPatch{Names: &[]domain.CreditName{}})
}

func patchCreditByName(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, id int64, patch domain.CreditPatch) (
	domain.VocabularyOutcome, []domain.Event, error,
) {
	_, _, changes, err := updateCreditInTx(ctx, tx, c, t, id, patch)
	if err != nil {
		return domain.VocabularyOutcome{}, nil, err
	}
	return domain.VocabularyOutcome{Changed: changes.any()}, nil, nil
}

func deleteCreditByName(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, name string) (domain.VocabularyOutcome, error) {
	id, found, err := soleCreditIDByName(ctx, tx, t, name)
	if err != nil || !found {
		return domain.VocabularyOutcome{}, err
	}
	return domain.VocabularyOutcome{Changed: true}, deleteCreditInTx(ctx, tx, c, t, id)
}

// mergeCreditsByName creates into, or takes the entry holding it, only when one of sources exists; it skips every
// source when several entries hold into.
func mergeCreditsByName(ctx context.Context, tx *sql.Tx, c *changes, t creditTables, into string, sources []string) (
	domain.VocabularyOutcome, []domain.Event, error,
) {
	normalized, err := domain.NormalizeCreditName(into)
	if err != nil {
		return domain.VocabularyOutcome{}, nil, err
	}
	ids, skipped, err := idsByName(sources, func(name string) (int64, bool, error) { return soleCreditIDByName(ctx, tx, t, name) })
	if err != nil || len(ids) == 0 {
		return domain.VocabularyOutcome{Skipped: skipped}, nil, err
	}
	target, found, err := creditIDByName(ctx, tx, t, normalized)
	if err != nil {
		return domain.VocabularyOutcome{}, nil, err
	}
	if _, sole, err := soleCreditIDByName(ctx, tx, t, normalized); err != nil || found && !sole {
		return domain.VocabularyOutcome{Skipped: sources}, nil, err
	}
	if !found {
		input := domain.CreditInput{Names: []domain.CreditName{{Name: normalized}}}
		if target, err = insertCredit(ctx, tx, c, t, input, nil); err != nil {
			return domain.VocabularyOutcome{}, nil, err
		}
	}
	ids = slices.DeleteFunc(ids, func(id int64) bool { return id == target })
	if len(ids) == 0 {
		return domain.VocabularyOutcome{Changed: !found, Skipped: skipped}, nil, nil
	}
	_, err = mergeCreditsInTx(ctx, tx, c, t, target, ids)
	return domain.VocabularyOutcome{Changed: true, Skipped: skipped}, nil, err
}
