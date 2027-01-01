package store

import (
	"context"
	"reflect"
	"testing"
)

const removeLLMVersion = 106

func TestRemoveLLMMigrationClosesTheirWork(t *testing.T) {
	db, provider := migrateTo(t, removeLLMVersion-1)
	execAll(t, db,
		`insert into activity_entries (id, kind, feature, subject_kind, subject_key, subject_label, status, reason,
			outcome, decider, created_at, updated_at) values
			(1, 'assistant_run', 'assistant', 'proposal', '1', 'tidy', 'running', 'processing', null, 'owner', 0, 0),
			(2, 'assistant_run', 'assistant', 'proposal', '2', 'tidy', 'done', null, 'completed', 'owner', 0, 0),
			(3, 'pipeline', 'import', 'video', 'a', 'a', 'attention', 'no_connection', null, 'rule', 0, 0),
			(4, 'import', 'import', 'video', 'a', 'a', 'attention', 'failed', null, 'rule', 0, 0)`,
		`insert into video_version_candidates (key_a, key_b, distance, created_at, judgement) values
			('a', 'b', 1, 0, 'no_connection'), ('a', 'c', 1, 0, 'failed')`,
		`insert into settings (key, value, updated_at) values ('ollama.endpoint', 'http://gpu', 0),
			('ollama.model', 'clef', 0), ('ollama.generation_model', 'clef', 0), ('auto_tag.endpoint', 'http://gpu', 0),
			('auto_tag.model', 'clef', 0), ('version_judging.enabled', 'true', 0)`)

	if _, err := provider.UpTo(context.Background(), removeLLMVersion); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string][][]any{
		`select id, status, reason, outcome, detail from activity_entries order by id`: {
			{int64(1), "done", nil, "failed", "The feature was removed before this finished."},
			{int64(2), "done", nil, "completed", nil},
			{int64(3), "attention", "undecided", nil, nil},
			{int64(4), "attention", "failed", nil, nil},
		},
		`select key_b, judgement from video_version_candidates order by key_b`: {{"b", "undecided"}, {"c", "failed"}},
		`select key from settings where key not like 'peer.%' order by key`:    {{"version_judging.enabled"}},
	} {
		if got := queryRows(t, db.sql, query, len(want[0])); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", query, got, want)
		}
	}
}
