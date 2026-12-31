-- +goose Up
-- SQLite cannot alter a CHECK in place; rebuild activity_entries to allow organization, tag and tag kind subjects and
-- to add the source, keeping every row.
create table activity_entries_new (
    id              integer primary key,
    kind            text    not null,
    feature         text    not null,
    subject_kind    text    not null check (subject_kind in ('video', 'pair', 'scan', 'folder', 'person', 'organization',
                                                         'tag', 'tag_kind', 'proposal')),
    subject_key     text    not null,
    subject_key_b   text,
    subject_label   text    not null,
    subject_label_b text,
    status          text    not null check (status in ('running', 'attention', 'done')),
    reason          text,
    outcome         text,
    detail          text,
    stage           text,
    undoes_id       integer,
    decider         text    not null check (decider in ('rule', 'ai', 'owner')),
    probability     real,
    undo_keys       text,
    undone_by       integer,
    tag_id          integer,
    decided_mark    integer,
    created_at      integer not null,
    updated_at      integer not null,
    scan_id         integer,
    superseded_by   integer,
    evidence        text,
    -- How the owner's change came in: 'api' for an API token, null for the app's own screens.
    source          text
);
insert into activity_entries_new
select id, kind, feature, subject_kind, subject_key, subject_key_b, subject_label, subject_label_b, status, reason,
       outcome, detail, stage, undoes_id, decider, probability, undo_keys, undone_by, tag_id, decided_mark,
       created_at, updated_at, scan_id, superseded_by, evidence, null
from activity_entries;
drop table activity_entries;
alter table activity_entries_new rename to activity_entries;
create index activity_entries_status_idx on activity_entries (status, id);
create index activity_entries_feature_idx on activity_entries (feature, id);
create index activity_entries_subject_idx on activity_entries (kind, subject_key, subject_key_b, id);

-- +goose Down
delete from activity_entries where kind in ('record_create', 'record_edit', 'record_rename', 'record_image',
                                            'record_merge', 'record_delete');
create table activity_entries_old (
    id              integer primary key,
    kind            text    not null,
    feature         text    not null,
    subject_kind    text    not null check (subject_kind in ('video', 'pair', 'scan', 'folder', 'person', 'proposal')),
    subject_key     text    not null,
    subject_key_b   text,
    subject_label   text    not null,
    subject_label_b text,
    status          text    not null check (status in ('running', 'attention', 'done')),
    reason          text,
    outcome         text,
    detail          text,
    stage           text,
    undoes_id       integer,
    decider         text    not null check (decider in ('rule', 'ai', 'owner')),
    probability     real,
    undo_keys       text,
    undone_by       integer,
    tag_id          integer,
    decided_mark    integer,
    created_at      integer not null,
    updated_at      integer not null,
    scan_id         integer,
    superseded_by   integer,
    evidence        text
);
insert into activity_entries_old
select id, kind, feature, subject_kind, subject_key, subject_key_b, subject_label, subject_label_b, status, reason,
       outcome, detail, stage, undoes_id, decider, probability, undo_keys, undone_by, tag_id, decided_mark,
       created_at, updated_at, scan_id, superseded_by, evidence
from activity_entries;
drop table activity_entries;
alter table activity_entries_old rename to activity_entries;
create index activity_entries_status_idx on activity_entries (status, id);
create index activity_entries_feature_idx on activity_entries (feature, id);
create index activity_entries_subject_idx on activity_entries (kind, subject_key, subject_key_b, id);
