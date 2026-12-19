package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func legacyDB(t *testing.T, schema string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "legacy.db")
	conn, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.Exec(schema)
	require.NoError(t, err)
	return path
}

func TestMigratePopulatedDatabaseOnce(t *testing.T) {
	path := legacyDB(t, `
		CREATE TABLE sessions (token TEXT PRIMARY KEY, user_id INTEGER, expires_at DATETIME);
		INSERT INTO sessions VALUES ('old', 1, datetime('now', '+1 day'));
		CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT, password_hash TEXT, created_at DATETIME);
		INSERT INTO users VALUES (1, 'user', 'hash', CURRENT_TIMESTAMP);
		CREATE TABLE expenses (id INTEGER PRIMARY KEY, amount REAL, description TEXT, category TEXT, date DATETIME, user_id INTEGER);
		INSERT INTO expenses VALUES (1, 10, 'Lunch', 'Food', CURRENT_TIMESTAMP, 1);
	`)
	db, err := NewDB(path)
	require.NoError(t, err)
	defer db.Close()
	session, err := db.ValidateSessionWithInfo("old")
	require.NoError(t, err)
	require.False(t, session.LastActivity.IsZero())
	require.NoError(t, db.CreateSession("new", 1, time.Now().Add(time.Hour)))
	row, err := db.GetExpense(1)
	require.NoError(t, err)
	require.False(t, row.UpdatedAt.IsZero())
	require.Equal(t, "Lunch", row.Description)
	require.NoError(t, db.CreateExpense(10, "new", "Food", row.Date, 1))
	var before, after int
	require.NoError(t, db.conn.QueryRow("PRAGMA schema_version").Scan(&before))
	require.NoError(t, db.migrate())
	require.NoError(t, db.conn.QueryRow("PRAGMA schema_version").Scan(&after))
	require.Equal(t, before, after)
}

func TestMigrationFailureRollsBack(t *testing.T) {
	path := legacyDB(t, `
		CREATE TABLE expenses (id INTEGER PRIMARY KEY, amount REAL, description TEXT, category TEXT, date DATETIME, user_id INTEGER);
		INSERT INTO expenses VALUES (1, 10, 'Lunch', 'Food', CURRENT_TIMESTAMP, 1);
		INSERT INTO expenses SELECT 2, amount, description, category, date, user_id FROM expenses;
	`)
	_, err := NewDB(path)
	require.ErrorContains(t, err, "UNIQUE constraint failed")
	conn, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer conn.Close()
	var version, count int
	require.NoError(t, conn.QueryRow("PRAGMA user_version").Scan(&version))
	require.Zero(t, version)
	require.NoError(t, conn.QueryRow("SELECT count(*) FROM pragma_table_info('expenses') WHERE name = 'updated_at'").Scan(&count))
	require.Zero(t, count)
	require.NoError(t, conn.QueryRow("SELECT count(*) FROM expenses").Scan(&count))
	require.Equal(t, 2, count)
}

func TestRejectNewerSchema(t *testing.T) {
	path := legacyDB(t, "PRAGMA user_version = 999")
	_, err := NewDB(path)
	require.ErrorContains(t, err, "unsupported schema version")
}

func TestLedgerGenerationAfterRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "current.db")
	backup := filepath.Join(dir, "backup.db")
	db, err := NewDB(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	original, err := db.LedgerGeneration()
	require.NoError(t, err)
	_, err = db.conn.Exec("VACUUM INTO ?", backup)
	require.NoError(t, err)

	row, err := db.InsertExpense(12, "Lunch", "Food", time.Now(), 1)
	require.NoError(t, err)
	inserted, err := db.LedgerGeneration()
	require.NoError(t, err)
	row.Amount = 15
	require.NoError(t, db.UpdateExpense(row))
	edited, err := db.LedgerGeneration()
	require.NoError(t, err)
	require.NoError(t, db.DeleteExpense(row.ID))
	deleted, err := db.LedgerGeneration()
	require.NoError(t, err)
	require.NotEqual(t, inserted, edited)
	require.NotEqual(t, edited, deleted)

	require.NoError(t, db.Close())
	reopened, err := NewDB(path)
	require.NoError(t, err)
	defer reopened.Close()
	last, err := reopened.LedgerGeneration()
	require.NoError(t, err)
	require.Equal(t, deleted, last)

	restored, err := NewDB(backup)
	require.NoError(t, err)
	defer restored.Close()
	before, err := restored.LedgerGeneration()
	require.NoError(t, err)
	require.Equal(t, original, before)
	replacement, err := restored.InsertExpense(10, "Breakfast", "Food", time.Now(), 1)
	require.NoError(t, err)
	require.Equal(t, row.ID, replacement.ID)
	for _, token := range []string{original, inserted, edited, deleted} {
		found, err := reopened.HasGeneration(token)
		require.NoError(t, err)
		require.True(t, found)
		found, err = restored.HasGeneration(token)
		require.NoError(t, err)
		require.Equal(t, token == original, found)
	}
}

func TestGenerationUpgradeFromV1(t *testing.T) {
	path := legacyDB(t, `
		CREATE TABLE expenses (id INTEGER PRIMARY KEY, amount REAL, description TEXT, category TEXT, date DATETIME, user_id INTEGER, updated_at DATETIME, deleted_at DATETIME);
		INSERT INTO expenses VALUES (1, 10, 'Lunch', 'Food', CURRENT_TIMESTAMP, 1, CURRENT_TIMESTAMP, NULL);
		PRAGMA user_version = 1;
	`)
	db, err := NewDB(path)
	require.NoError(t, err)
	defer db.Close()
	before, err := db.LedgerGeneration()
	require.NoError(t, err)
	require.NotEmpty(t, before)
	_, err = db.GetExpense(1)
	require.NoError(t, err)
	require.NoError(t, db.ClearExpenses())
	found, err := db.HasGeneration(before)
	require.NoError(t, err)
	require.False(t, found, "a hard delete leaves no tombstone to sync")
	after, err := db.LedgerGeneration()
	require.NoError(t, err)
	require.NotEmpty(t, after)
}

func TestLedgerDeltaIgnoresClockAndCoalescesChanges(t *testing.T) {
	db, err := NewDB(filepath.Join(t.TempDir(), "delta.db"))
	require.NoError(t, err)
	defer db.Close()
	base, err := db.LedgerGeneration()
	require.NoError(t, err)
	first, err := db.InsertExpense(10, "Coffee", "Food", time.Now(), 1)
	require.NoError(t, err)
	second, err := db.InsertExpense(20, "Lunch", "Food", time.Now(), 1)
	require.NoError(t, err)
	require.NoError(t, db.DeleteExpense(second.ID))
	_, err = db.conn.Exec("UPDATE expenses SET amount = 11, updated_at = '2000-01-01 00:00:00' WHERE id = ?", first.ID)
	require.NoError(t, err)
	delta, err := db.ReadLedger(base)
	require.NoError(t, err)
	require.Len(t, delta.Updated, 1)
	require.Equal(t, first.ID, delta.Updated[0].ID)
	require.InDelta(t, 11.0, delta.Updated[0].Amount, 0.001)
	require.Equal(t, 2000, delta.Updated[0].UpdatedAt.Year())
	require.Equal(t, []int64{second.ID}, delta.DeletedIDs)
	next, err := db.ReadLedger(delta.Generation)
	require.NoError(t, err)
	require.Empty(t, next.Updated)
	require.Empty(t, next.DeletedIDs)
}
