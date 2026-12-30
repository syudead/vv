-- +goose Up
-- The signing key is stored in plaintext because each delivery is signed with it.
create table webhooks (
    id         integer primary key autoincrement,
    url        text    not null,
    events     text    not null,
    enabled    integer not null default 1 check (enabled in (0, 1)),
    secret     text    not null,
    created_at integer not null
);

-- +goose Down
drop table webhooks;
