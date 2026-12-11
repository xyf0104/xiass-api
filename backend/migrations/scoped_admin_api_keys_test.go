package migrations

import (
	"strings"
	"testing"
)

func TestScopedAdminAPIKeysMigration(t *testing.T) {
	entries, err := FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "281_") && entry.Name() != "281_scoped_admin_api_keys.sql" {
			t.Fatalf("migration number 281 is also used by %s", entry.Name())
		}
	}

	raw, err := FS.ReadFile("281_scoped_admin_api_keys.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		"CREATE TABLE IF NOT EXISTS scoped_admin_api_keys",
		"key_hash VARCHAR(64) NOT NULL",
		"created_by BIGINT NOT NULL REFERENCES users(id)",
		"ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ",
	} {
		if !strings.Contains(string(raw), fragment) {
			t.Errorf("missing migration invariant %q", fragment)
		}
	}
}
