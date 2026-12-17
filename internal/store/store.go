// Package store owns the single-process SQLite database and its schema.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"greencloud-monitor/internal/model"
	_ "modernc.org/sqlite"
)

type Store struct {
	db        *sql.DB
	lockFile  *os.File
	closeOnce sync.Once
	closeErr  error
}

func Open(dbPath string, defaultIntervalS int) (*Store, error) {
	path, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot exclusively lock %s: %w", f.Name(), err)
	}

	// Keep pragmas on the DSN so replacement connections inherit the same settings.
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}
	db, err := sql.Open("sqlite", uri.String()+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)")
	if err != nil {
		unlock(f)
		f.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, lockFile: f}
	if err := s.migrate(defaultIntervalS); err != nil {
		s.Close()
		return nil, fmt.Errorf("initialize sqlite: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		// Keep the file in place. Unlinking it could let a competing writer lock a different inode.
		s.closeErr = errors.Join(s.db.Close(), unlock(s.lockFile), s.lockFile.Close())
	})
	return s.closeErr
}

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// WithTx runs a short transaction. Use only tx inside fn: the pool has a single connection.
func (s *Store) WithTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

//go:embed schema_v1.sql
var schemaV1 string

//go:embed schema_v2.sql
var schemaV2 string

//go:embed schema_v3.sql
var schemaV3 string

func (s *Store) migrate(defaultIntervalS int) error {
	return s.WithTx(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY)`); err != nil {
			return err
		}
		var version int
		if err := tx.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&version); err != nil {
			return err
		}
		switch version {
		case 3:
			return nil
		case 0:
			if _, err := tx.Exec(schemaV1); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO sources(url,host,title,parser_key,interval_s,next_due_at) VALUES(?,?,?,?,?,0)`, model.DefaultSourceURL, model.DefaultSourceHost, model.DefaultSourceTitle, model.DefaultSourceParserKey, defaultIntervalS); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO schema_migrations(version) VALUES(1)`); err != nil {
				return err
			}
			fallthrough
		case 1:
			if _, err := tx.Exec(schemaV2); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO schema_migrations(version) VALUES(2)`); err != nil {
				return err
			}
			fallthrough
		case 2:
			if _, err := tx.Exec(schemaV3); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO schema_migrations(version) VALUES(3)`)
			return err
		default:
			return fmt.Errorf("unsupported schema version %d", version)
		}
	})
}
