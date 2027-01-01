-- +goose Up
-- The edited sort orders groups by their latest member edit, so an edit marks the groups that hold the video.
alter table group_values add column edited_at integer;

-- +goose StatementBegin
create trigger video_edits_collection_i after insert on video_edits begin
    insert into collection_changes (kind, id)
    select distinct 'group', gi.group_id from group_items gi
    where gi.content_key in (new.content_key) or gi.content_key in (
        select b.user_key from video_bundle_members bm join video_bundles b on b.id = bm.bundle_id
        where bm.content_key in (new.content_key));
end;
-- +goose StatementEnd

-- +goose StatementBegin
create trigger video_edits_collection_u after update on video_edits begin
    insert into collection_changes (kind, id)
    select distinct 'group', gi.group_id from group_items gi
    where gi.content_key in (old.content_key, new.content_key) or gi.content_key in (
        select b.user_key from video_bundle_members bm join video_bundles b on b.id = bm.bundle_id
        where bm.content_key in (old.content_key, new.content_key));
end;
-- +goose StatementEnd

-- +goose StatementBegin
create trigger video_edits_collection_d after delete on video_edits begin
    insert into collection_changes (kind, id)
    select distinct 'group', gi.group_id from group_items gi
    where gi.content_key in (old.content_key) or gi.content_key in (
        select b.user_key from video_bundle_members bm join video_bundles b on b.id = bm.bundle_id
        where bm.content_key in (old.content_key));
end;
-- +goose StatementEnd

insert into collection_changes values ('group', 0);

-- +goose Down
drop trigger video_edits_collection_i;
drop trigger video_edits_collection_u;
drop trigger video_edits_collection_d;
alter table group_values drop column edited_at;
