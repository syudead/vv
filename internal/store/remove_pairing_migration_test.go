package store

import (
	"context"
	"testing"
)

const removePairingVersion = 107

func TestRemovePairingMigrationForgetsTheCredentials(t *testing.T) {
	db, provider := migrateTo(t, removePairingVersion-1)
	execAll(t, db,
		`insert into peer_link (node_id, name, address, secret, paired_at, slot) values ('a', 'nas', 'http://nas', 'vvp_x', 0, 1)`,
		`insert into peer_grant (node_id, name, secret_hash, paired_at) values ('b', 'laptop', 'hash', 0)`,
		`insert into peer_media_folders (node_id, folder_id, path, version, refreshed_at) values ('a', 1, '/media', 1, 0)`)

	if _, err := provider.UpTo(context.Background(), removePairingVersion); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"peer_link", "peer_grant", "peer_media_folders"} {
		if rows := queryRows(t, db.sql, `select 1 from `+table, 1); len(rows) != 0 {
			t.Errorf("%s keeps %d rows, want none", table, len(rows))
		}
	}
}
