-- +goose Up
-- Close what plugins, face recognition, auto-tagging and ComfyUI left behind. Their tables and columns stay, unread,
-- until a later release drops them.
delete from jobs where kind in ('auto_tag', 'face', 'face_image', 'face_cast', 'queue_face_images');

-- Nothing confirms or rejects a suggested tag on a video any more, so every suggestion becomes an ordinary tag.
update video_tags set tentative = 0 where tentative = 1;

-- No run finishes or retries these entries, so an open one would stay open.
update activity_entries
set status = 'done', reason = null, outcome = 'failed',
    detail = coalesce(nullif(detail, ''), 'The feature was removed before this finished.')
where kind in ('auto_tag', 'work_info_fetch', 'face_analysis', 'face_merge') and status <> 'done';

-- Roll the open pipelines up again without them, as domain.PipelineState does: running work wins, then the oldest
-- member needing attention, then the import member's outcome. A member replaced inside its pipeline does not count.
create temp table open_pipelines as
select p.id as pipeline_id, e.id as entry_id, e.kind, e.status, e.reason, e.outcome, m.joined_at
from activity_entries p
join activity_pipeline_members m on m.pipeline_id = p.id
join activity_entries e on e.id = m.entry_id
where p.kind = 'pipeline' and p.status <> 'done'
  and exists (select 1 from activity_pipeline_members r join activity_entries re on re.id = r.entry_id
              where r.pipeline_id = p.id and re.kind in ('auto_tag', 'work_info_fetch', 'face_analysis', 'face_merge'))
  and not exists (select 1 from activity_pipeline_members s
                  where s.pipeline_id = p.id and s.entry_id = e.superseded_by);
update activity_entries as p
set status = 'running',
    reason = case when exists (select 1 from open_pipelines o where o.pipeline_id = p.id
                               and o.status = 'running' and o.reason = 'processing') then 'processing' else 'waiting' end,
    outcome = null
where p.id in (select pipeline_id from open_pipelines where status = 'running');
update activity_entries as p
set status = 'attention', outcome = null,
    reason = (select o.reason from open_pipelines o where o.pipeline_id = p.id and o.status = 'attention'
              order by o.joined_at, o.entry_id limit 1)
where p.id in (select pipeline_id from open_pipelines group by pipeline_id
               having sum(status = 'running') = 0 and sum(status = 'attention') > 0);
update activity_entries as p
set status = 'done', reason = null,
    outcome = case
        when exists (select 1 from open_pipelines o where o.pipeline_id = p.id and o.kind = 'import'
                     and o.outcome = 'gone') then 'gone'
        when exists (select 1 from open_pipelines o where o.pipeline_id = p.id and o.kind = 'import'
                     and o.outcome = 'superseded') then 'superseded'
        else 'completed' end
where p.id in (select pipeline_id from open_pipelines group by pipeline_id having sum(status <> 'done') = 0);
drop table open_pipelines;

-- The history of the removed features files under the ones that remain.
update activity_entries set feature = 'tags' where feature = 'auto_tagging';
update activity_entries set feature = 'work_info' where feature = 'face_recognition';

-- The people review rested on face similarity.
delete from assistant_review_runs where kind = 'people';
delete from assistant_review_dismissals where kind = 'people';

-- auto_tag.endpoint and auto_tag.model stay: the Ollama connection still reads them where ollama.* is not saved.
delete from settings where key in (
    'comfyui.provider', 'comfyui.url', 'comfyui.api_key', 'comfyui.model',
    'auto_tag.feature_enabled', 'auto_tag.after_import', 'auto_tag.threshold', 'auto_tag.tentative_threshold',
    'face.enabled', 'face.recognizer', 'face.generation', 'work_info_plugins.proxy_url');

-- +goose Down
-- Removed rows are not restored.
select 1;
