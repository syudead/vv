package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/syudead/vv/internal/domain"
)

// ListPasskeys returns every passkey, newest first. They survive credential changes, as API tokens do.
func (s *AuthStore) ListPasskeys(ctx context.Context) ([]domain.Passkey, error) {
	rows, err := s.sql.QueryContext(ctx, `
		select id, name, domain, credential_id, user_handle, public_key, sign_count, backup_eligible,
		       created_at, last_used_at
		  from passkeys
		 order by created_at desc, id desc`)
	if err != nil {
		return nil, fmt.Errorf("cannot list passkeys: %w", err)
	}
	defer func() { _ = rows.Close() }()

	passkeys := []domain.Passkey{}
	for rows.Next() {
		var (
			passkey    domain.Passkey
			credential = &passkey.Credential
			created    int64
			lastUsed   sql.NullInt64
		)
		if err := rows.Scan(&passkey.ID, &passkey.Name, &passkey.Domain, &credential.ID, &credential.UserHandle,
			&credential.PublicKey, &credential.SignCount, &credential.BackupEligible, &created, &lastUsed); err != nil {
			return nil, fmt.Errorf("cannot list passkeys: %w", err)
		}
		passkey.CreatedAt = time.Unix(created, 0)
		if lastUsed.Valid {
			passkey.LastUsedAt = time.Unix(lastUsed.Int64, 0)
		}
		passkeys = append(passkeys, passkey)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cannot list passkeys: %w", err)
	}
	return passkeys, nil
}

// AddPasskey rechecks the registering session in the same statement, so a credential change in between stops it.
func (s *AuthStore) AddPasskey(
	ctx context.Context, sessionToken string, passkey domain.Passkey, now time.Time,
) (domain.Passkey, error) {
	credential := passkey.Credential
	res, err := s.sql.ExecContext(ctx, `
		insert into passkeys (name, domain, credential_id, user_handle, public_key, sign_count, backup_eligible, created_at)
		select ?, ?, ?, ?, ?, ?, ?, ?
		  from sessions s
		  join account a on a.id = ? and a.version = s.account_version
		 where s.token_hash = ? and s.expires_at > ?`,
		passkey.Name, passkey.Domain, credential.ID, credential.UserHandle, credential.PublicKey, credential.SignCount,
		credential.BackupEligible, now.Unix(), accountID, sessionTokenHash(sessionToken), now.Unix())
	if err != nil {
		return domain.Passkey{}, fmt.Errorf("cannot save the passkey: %w", err)
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return domain.Passkey{}, fmt.Errorf("cannot save the passkey: %w", err)
	}
	if inserted == 0 {
		return domain.Passkey{}, domain.ErrSessionNotValid
	}
	if passkey.ID, err = res.LastInsertId(); err != nil {
		return domain.Passkey{}, fmt.Errorf("cannot save the passkey: %w", err)
	}
	passkey.CreatedAt = time.Unix(now.Unix(), 0)
	return passkey, nil
}

func (s *AuthStore) DeletePasskey(ctx context.Context, id int64) error {
	if _, err := s.sql.ExecContext(ctx, `delete from passkeys where id = ?`, id); err != nil {
		return fmt.Errorf("cannot delete the passkey: %w", err)
	}
	return nil
}

// AddPasskeySession records the use and adds the session in one transaction; a passkey deleted meanwhile returns
// domain.ErrNotFound and adds nothing.
func (s *AuthStore) AddPasskeySession(
	ctx context.Context, passkey domain.Passkey, session domain.NewSession, now time.Time,
) error {
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("cannot save the session: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`update passkeys set sign_count = ?, last_used_at = ? where id = ?`,
		passkey.Credential.SignCount, now.Unix(), passkey.ID)
	if err != nil {
		return fmt.Errorf("cannot record the passkey use: %w", err)
	}
	updated, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("cannot record the passkey use: %w", err)
	}
	if updated == 0 {
		return domain.ErrNotFound
	}
	if err := replaceSession(ctx, tx, session, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("cannot commit the session: %w", err)
	}
	return nil
}
