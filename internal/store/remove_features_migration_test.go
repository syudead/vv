package store

import (
	"context"
	"reflect"
	"testing"
)

const removeFeaturesVersion = 103

func TestRemoveFeaturesMigrationClosesTheirWork(t *testing.T) {
	db, provider := migrateTo(t, removeFeaturesVersion-1)
	execAll(t, db,
		`insert into jobs (kind, subject_key, state, created_at, updated_at) values
			('auto_tag', 'a', 'queued', 1, 1), ('face', 'a', 'running', 1, 1), ('face_image', '1', 'failed', 1, 1)`,
		`insert into jobs (kind, state, created_at, updated_at) values
			('queue_face_images', 'queued', 1, 1), ('queue_keyframes', 'queued', 1, 1)`,
		`insert into tags (id, created_at) values (1, 0), (2, 0)`,
		`insert into video_tags (content_key, tag_id, created_at, tentative) values ('a', 1, 0, 1), ('a', 2, 0, 0)`,
		`insert into settings (key, value, updated_at) values ('auto_tag.endpoint', 'http://gpu', 0),
			('auto_tag.threshold', '0.8', 0), ('comfyui.api_key', 'key', 0), ('face.enabled', '1', 0),
			('ollama.model', 'clef', 0)`,
		`insert into assistant_review_runs (id, kind, request, status, started_at) values
			(1, 'people', '', 'running', 0), (2, 'tags', '', 'done', 0)`,
		`insert into assistant_review_candidates (run_id, members, set_key, probability, state) values
			(1, '[]', 'x', 0.5, 'listed'), (2, '[]', 'y', 0.5, 'listed')`,
		`insert into assistant_review_dismissals (kind, set_key, rejected_at) values ('people', 'x', 0), ('works', 'y', 0)`)

	if _, err := provider.UpTo(context.Background(), removeFeaturesVersion); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string][][]any{
		`select kind from jobs`: {{"queue_keyframes"}},
		`select tag_id, tentative from video_tags order by tag_id`:          {{int64(1), int64(0)}, {int64(2), int64(0)}},
		`select key from settings where key not like 'peer.%' order by key`: {{"auto_tag.endpoint"}, {"ollama.model"}},
		`select kind from assistant_review_runs`:                            {{"tags"}},
		`select set_key from assistant_review_candidates`:                   {{"y"}},
		`select kind from assistant_review_dismissals`:                      {{"works"}},
	} {
		if got := queryRows(t, db.sql, query, len(want[0])); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", query, got, want)
		}
	}
}

// Each pipeline holds an import and an entry of a removed feature, whose own open state no longer counts.
func TestRemoveFeaturesMigrationClosesActivityAndItsPipelines(t *testing.T) {
	db, provider := migrateTo(t, removeFeaturesVersion-1)
	execAll(t, db,
		`insert into activity_entries (id, kind, feature, subject_kind, subject_key, subject_label, status, reason,
			outcome, detail, decider, created_at, updated_at) values
			(1, 'pipeline', 'import', 'video', 'a', 'a', 'running', 'processing', null, null, 'rule', 0, 0),
			(2, 'import', 'import', 'video', 'a', 'a', 'done', null, 'completed', null, 'rule', 0, 0),
			(3, 'auto_tag', 'auto_tagging', 'video', 'a', 'a', 'running', 'processing', null, null, 'rule', 0, 0),
			(4, 'pipeline', 'import', 'video', 'b', 'b', 'attention', 'failed', null, null, 'rule', 0, 0),
			(5, 'import', 'import', 'video', 'b', 'b', 'done', null, 'gone', null, 'rule', 0, 0),
			(6, 'face_analysis', 'face_recognition', 'video', 'b', 'b', 'attention', 'failed', null, 'no model', 'rule', 0, 0),
			(7, 'pipeline', 'import', 'video', 'c', 'c', 'attention', 'failed', null, null, 'rule', 0, 0),
			(8, 'import', 'import', 'video', 'c', 'c', 'attention', 'interrupted', null, null, 'rule', 0, 0),
			(9, 'auto_tag', 'auto_tagging', 'video', 'c', 'c', 'attention', 'failed', null, null, 'rule', 0, 0),
			(10, 'pipeline', 'import', 'video', 'd', 'd', 'running', 'processing', null, null, 'rule', 0, 0),
			(11, 'import', 'import', 'video', 'd', 'd', 'running', 'waiting', null, null, 'rule', 0, 0),
			(12, 'auto_tag', 'auto_tagging', 'video', 'd', 'd', 'running', 'processing', null, null, 'rule', 0, 0),
			(13, 'auto_tag', 'auto_tagging', 'video', 'e', 'e', 'done', null, 'completed', null, 'ai', 0, 0),
			(14, 'pipeline', 'import', 'video', 'f', 'f', 'attention', 'failed', null, null, 'rule', 0, 0),
			(15, 'import', 'import', 'video', 'f', 'f', 'attention', 'failed', null, null, 'rule', 0, 0),
			(16, 'import', 'import', 'video', 'f', 'f', 'done', null, 'completed', null, 'rule', 0, 0),
			(17, 'auto_tag', 'auto_tagging', 'video', 'f', 'f', 'attention', 'failed', null, null, 'rule', 0, 0)`,
		`update activity_entries set superseded_by = 16 where id = 15`,
		`insert into activity_pipeline_members (pipeline_id, entry_id, joined_at) values
			(1, 2, 1), (1, 3, 2), (4, 5, 1), (4, 6, 2), (7, 9, 1), (7, 8, 2), (10, 11, 1), (10, 12, 2),
			(14, 15, 1), (14, 16, 2), (14, 17, 3)`)

	if _, err := provider.UpTo(context.Background(), removeFeaturesVersion); err != nil {
		t.Fatal(err)
	}
	const removed = "The feature was removed before this finished."
	want := [][]any{
		{int64(1), "import", "done", nil, "completed", nil},
		{int64(3), "tags", "done", nil, "failed", removed},
		{int64(4), "import", "done", nil, "gone", nil},
		{int64(6), "work_info", "done", nil, "failed", "no model"},
		{int64(7), "import", "attention", "interrupted", nil, nil},
		{int64(9), "tags", "done", nil, "failed", removed},
		{int64(10), "import", "running", "waiting", nil, nil},
		{int64(12), "tags", "done", nil, "failed", removed},
		{int64(13), "tags", "done", nil, "completed", nil},
		{int64(14), "import", "done", nil, "completed", nil},
		{int64(17), "tags", "done", nil, "failed", removed},
	}
	if got := queryRows(t, db.sql, `select id, feature, status, reason, outcome, detail from activity_entries
		where kind <> 'import' order by id`, 6); !reflect.DeepEqual(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}
}
