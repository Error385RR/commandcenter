package storage

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"

	"commandcenter/internal/coordinator"
)

type SQLiteStore struct {
	db *sql.DB
}

// OpenStore opens or creates the database at path.
func OpenStore(path string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection avoids "database is locked" errors between writers.
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &SQLiteStore{db}, nil
}

// migrations are applied in order. Never edit a released one; append instead.
var migrations = []string{
	`CREATE TABLE IF NOT EXISTS records (
		kind TEXT NOT NULL,
		id   TEXT NOT NULL,
		data BLOB NOT NULL,
		PRIMARY KEY (kind, id)
	)`,
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database version %d is newer than this program", version)
	}
	for ; version < len(migrations); version++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		_, err = tx.Exec(migrations[version])
		if err == nil {
			_, err = tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version+1))
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			tx.Rollback()
			return err
		}
	}
	return nil
}

// Backup writes a consistent copy of the database to a new file.
func (s *SQLiteStore) Backup(dest string) error {
	_, err := s.db.Exec(`VACUUM INTO ?`, dest)
	return err
}

func (s *SQLiteStore) Delete(records ...coordinator.Record) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range records {
		if _, err := tx.Exec(`DELETE FROM records WHERE kind = ? AND id = ?`, r.Kind, r.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteStore) Close() error { return s.db.Close() }

func (s *SQLiteStore) Save(records ...coordinator.Record) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range records {
		_, err := tx.Exec(`INSERT INTO records (kind, id, data) VALUES (?, ?, ?)
			ON CONFLICT (kind, id) DO UPDATE SET data = excluded.data`, r.Kind, r.ID, r.Data)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteStore) Load() ([]coordinator.Record, error) {
	rows, err := s.db.Query(`SELECT kind, id, data FROM records`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []coordinator.Record
	for rows.Next() {
		var r coordinator.Record
		if err := rows.Scan(&r.Kind, &r.ID, &r.Data); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
