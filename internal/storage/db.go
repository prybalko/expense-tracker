package storage

import (
	"database/sql"
	"fmt"

	// Import sqlite driver
	_ "modernc.org/sqlite"
)

// DB wraps a sql.DB connection.
type DB struct {
	conn *sql.DB
}

// NewDB opens a database connection and runs migrations.
func NewDB(path string) (*DB, error) {
	// busy_timeout waits for a competing writer instead of failing with SQLITE_BUSY, and WAL
	// lets readers run during a commit. They sit on the DSN so every pooled connection gets them.
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	db := &DB{conn: conn}
	if err := db.migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	return db, nil
}

func (db *DB) migrate() error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if err := migrateV1(tx); err != nil {
			return fmt.Errorf("migrate to schema 1: %w", err)
		}
		fallthrough
	case 1:
		if err := migrateV2(tx); err != nil {
			return fmt.Errorf("migrate to schema 2: %w", err)
		}
	case 2:
	default:
		return fmt.Errorf("unsupported schema version %d", version)
	}
	return tx.Commit()
}

func migrateV1(tx *sql.Tx) error {
	if _, err := tx.Exec(
		`CREATE TABLE IF NOT EXISTS expenses (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			amount REAL NOT NULL,
			description TEXT NOT NULL,
			category TEXT NOT NULL,
			date DATETIME NOT NULL
		);
		CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT UNIQUE NOT NULL,
			password_hash TEXT NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE IF NOT EXISTS sessions (
			token TEXT PRIMARY KEY,
			user_id INTEGER NOT NULL,
			expires_at DATETIME NOT NULL,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
		);`); err != nil {
		return err
	}

	// Unversioned databases may have any subset of these columns.
	for _, col := range []struct{ table, name, statement string }{
		{"expenses", "user_id", "ALTER TABLE expenses ADD COLUMN user_id INTEGER REFERENCES users(id)"},
		{"expenses", "updated_at", "ALTER TABLE expenses ADD COLUMN updated_at DATETIME"},
		{"expenses", "deleted_at", "ALTER TABLE expenses ADD COLUMN deleted_at DATETIME"},
		{"sessions", "last_activity", "ALTER TABLE sessions ADD COLUMN last_activity DATETIME"},
	} {
		var exists bool
		err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name = ?)", col.table, col.name).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := tx.Exec(col.statement); err != nil {
			return err
		}
	}

	_, err := tx.Exec(`
		UPDATE sessions SET last_activity = CURRENT_TIMESTAMP WHERE last_activity IS NULL;
		UPDATE expenses SET updated_at = CURRENT_TIMESTAMP WHERE updated_at IS NULL;
		DROP INDEX IF EXISTS expenses_date_amount_description_uindex;
		DROP INDEX IF EXISTS expenses_user_date_amount_description_uindex;
		CREATE UNIQUE INDEX expenses_user_date_amount_description_uindex
			ON expenses (user_id, date, amount, description) WHERE deleted_at IS NULL;
		DROP INDEX IF EXISTS expenses_user_updated_at_idx;
		DROP INDEX IF EXISTS expenses_user_deleted_at_idx;
		CREATE INDEX expenses_updated_at_idx ON expenses (updated_at) WHERE deleted_at IS NULL;
		CREATE INDEX expenses_deleted_at_idx ON expenses (deleted_at) WHERE deleted_at IS NOT NULL;
		CREATE INDEX expenses_date_idx ON expenses (date DESC, id DESC) WHERE deleted_at IS NULL;
		PRAGMA user_version = 1;
	`)
	return err
}

// A restored backup lacks the tokens issued after it was taken, even if
// new writes have since reused the same expense IDs.
func migrateV2(tx *sql.Tx) error {
	_, err := tx.Exec(`
		CREATE TABLE ledger_generations (
			seq INTEGER PRIMARY KEY,
			token TEXT UNIQUE NOT NULL,
			expense_id INTEGER
		);
		INSERT INTO ledger_generations(token) VALUES (lower(hex(randomblob(16))));
		CREATE TRIGGER ledger_insert AFTER INSERT ON expenses BEGIN
			INSERT INTO ledger_generations(token, expense_id) VALUES (lower(hex(randomblob(16))), NEW.id);
		END;
		CREATE TRIGGER ledger_update AFTER UPDATE ON expenses BEGIN
			INSERT INTO ledger_generations(token, expense_id) VALUES (lower(hex(randomblob(16))), NEW.id);
		END;
		CREATE TRIGGER ledger_hard_delete AFTER DELETE ON expenses BEGIN
			DELETE FROM ledger_generations;
			INSERT INTO ledger_generations(token) VALUES (lower(hex(randomblob(16))));
		END;
		PRAGMA user_version = 2;
	`)
	return err
}

const latestGeneration = "SELECT token FROM ledger_generations ORDER BY seq DESC LIMIT 1"

// LedgerGeneration returns the newest marker, including changes made by other connections.
func (db *DB) LedgerGeneration() (string, error) {
	var token string
	err := db.conn.QueryRow(latestGeneration).Scan(&token)
	return token, err
}

// HasGeneration accepts older markers only while their history survives.
func (db *DB) HasGeneration(token string) (bool, error) {
	var found bool
	err := db.conn.QueryRow("SELECT EXISTS(SELECT 1 FROM ledger_generations WHERE token = ?)", token).Scan(&found)
	return found, err
}

// Close closes the database connection.
func (db *DB) Close() error {
	return db.conn.Close()
}
