package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/syudead/vv/internal/domain"
)

// The owner's changes to people, organizations, tags and tag kinds, written atomically with the change.

// recordNameSQL reads the current name of the record whose id is j.value.
var recordNameSQL = map[domain.ActivitySubjectKind]string{
	domain.ActivitySubjectPerson:       `select name from people_names where person_id = j.value and position = 0`,
	domain.ActivitySubjectOrganization: `select name from organization_names where organization_id = j.value and position = 0`,
	domain.ActivitySubjectTag:          `select name from tag_names where tag_id = j.value and canonical = 1`,
	domain.ActivitySubjectTagKind:      `select name from tag_kinds where id = j.value`,
}

// recordRecordActivity writes one done entry per existing record in ids, labelled with its current name, so call it
// before a delete and after any other change.
func recordRecordActivity(
	ctx context.Context, tx queryExecer, c *changes, kind domain.ActivityKind, subject domain.ActivitySubjectKind,
	detail string, ids ...int64,
) error {
	feature, ok := kind.Feature(subject)
	if !ok {
		return fmt.Errorf("cannot record the owner's activity: unknown kind %q of %q", kind, subject)
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("cannot record the owner's activity: %w", err)
	}
	at := time.Now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `insert into activity_entries (kind, feature, subject_kind, subject_key,
			subject_label, status, outcome, detail, decider, source, created_at, updated_at)
		select ?, ?, ?, cast(j.value as text), coalesce((`+recordNameSQL[subject]+`), ''), ?, ?, ?, ?, ?, ?, ?
		from json_each(?) j order by j.key`,
		string(kind), string(feature), string(subject), string(domain.ActivityDone), string(domain.ActivityCompleted),
		nullableString(detail), string(domain.ActivityByOwner), activitySource(ctx, domain.ActivityByOwner), at, at,
		string(encoded)); err != nil {
		return fmt.Errorf("cannot record the owner's activity: %w", err)
	}
	if len(ids) > 0 {
		c.activityChanged()
	}
	return nil
}

// recordNames joins the names of the records in ids order for a merge entry, leaving out unnamed ones; read them
// before the merge deletes the records.
func recordNames(ctx context.Context, tx queryExecer, subject domain.ActivitySubjectKind, ids []int64) (string, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return "", fmt.Errorf("cannot read the merged names: %w", err)
	}
	names, err := queryStrings(ctx, tx, `select name from (select j.key, (`+recordNameSQL[subject]+`) as name
		from json_each(?) j) where name is not null order by key`, string(encoded))
	if err != nil {
		return "", fmt.Errorf("cannot read the merged names: %w", err)
	}
	return strings.Join(names, ", "), nil
}

func (t creditTables) activitySubject() domain.ActivitySubjectKind {
	if t.kind == domain.CreditPerson {
		return domain.ActivitySubjectPerson
	}
	return domain.ActivitySubjectOrganization
}
