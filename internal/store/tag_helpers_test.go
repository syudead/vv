package store

import (
	"context"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

func createTestTag(t *testing.T, db *DB, name string) domain.Tag {
	t.Helper()
	tag, err := db.Tags().CreateTag(context.Background(), name)
	if err != nil {
		t.Fatalf("CreateTag(%q): %v", name, err)
	}
	return tag
}

func allTagCount(t *testing.T, db *DB) int {
	t.Helper()
	var n int
	if err := db.sql.QueryRow(`select count(*) from tags`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
