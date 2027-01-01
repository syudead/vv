-- +goose Up
-- Close what the assistant and the AI part of duplicate judging left behind. The assistant_* tables stay, unread,
-- until a later release drops them.

-- No run finishes these entries any more, so an open one would stay open.
update activity_entries
set status = 'done', reason = null, outcome = 'failed',
    detail = coalesce(nullif(detail, ''), 'The feature was removed before this finished.')
where kind = 'assistant_run' and status <> 'done';

-- A pair that waited for a connection is the owner's to decide, as the frames and file properties did not settle it.
update video_version_candidates set judgement = 'undecided' where judgement = 'no_connection';
update activity_entries set reason = 'undecided' where reason = 'no_connection';

delete from settings where key in (
    'ollama.endpoint', 'ollama.model', 'ollama.generation_model', 'auto_tag.endpoint', 'auto_tag.model');

-- +goose Down
-- Removed rows are not restored.
select 1;
