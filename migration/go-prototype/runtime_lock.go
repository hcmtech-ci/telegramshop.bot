package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
)

// Use the Python runtime's rollback-mode guard. All Go commands take exclusive
// ownership because the two runtimes cannot safely share application writers.
func holdRuntime(ctx context.Context, dir string) (func(), error) {
	path := filepath.Join(dir, ".shop-runtime.sqlite3")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, errors.New("could not create application runtime guard")
	}
	db, err := sql.Open("sqlite", sqliteURI(path, "rw")+"&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	release := func() {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		_ = conn.Close()
		_ = db.Close()
	}
	var mode string
	if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "delete" {
		release()
		return nil, errors.New("application runtime guard requires DELETE journaling")
	}
	if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE; CREATE TABLE IF NOT EXISTS guard (id INTEGER PRIMARY KEY)"); err != nil {
		release()
		return nil, errors.New("application data is in use")
	}
	// The guard table must survive closing Go so an existing Python service can
	// open it. Initialize it once, then reacquire before touching app databases.
	if _, err := conn.ExecContext(ctx, "COMMIT; BEGIN EXCLUSIVE"); err != nil {
		release()
		return nil, errors.New("application data is in use")
	}
	return release, nil
}
