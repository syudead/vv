-- +goose Up
-- Passkeys are persistent user data: each signs the owner in beside the password.
create table passkeys (
    id              integer primary key autoincrement,
    name            text    not null,
    -- The domain the passkey was registered at; browsers offer it nowhere else.
    domain          text    not null,
    credential_id   blob    not null unique,
    user_handle     blob    not null,
    -- COSE public key; the private key never leaves the authenticator.
    public_key      blob    not null,
    sign_count      integer not null check (sign_count >= 0),
    backup_eligible integer not null check (backup_eligible in (0, 1)),
    created_at      integer not null,
    last_used_at    integer
);

-- +goose Down
drop table if exists passkeys;
