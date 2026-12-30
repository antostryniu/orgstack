package tests

import (
	"os"
	"testing"
)

// TestMain chooses the test database, Laravel-style: laraveltest with
// RefreshDatabase gives every test a fresh migrated database.
//
//   - DATABASE_URL unset → sqlite::memory: (default, zero dependencies).
//   - DATABASE_URL=sqlite:... → your own sqlite file.
//   - DATABASE_URL=postgres://... → your own server (e.g. the trust-auth
//     container from an app checkout).
func TestMain(m *testing.M) {
	if os.Getenv("DATABASE_URL") == "" {
		os.Setenv("DATABASE_URL", "sqlite::memory:")
	}
	databaseURL = os.Getenv("DATABASE_URL")
	os.Exit(m.Run())
}
