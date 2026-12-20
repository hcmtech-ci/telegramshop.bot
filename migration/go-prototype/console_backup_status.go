package main

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

var consoleBackupVerifyWork = make(chan struct{}, 1)

var backupConsoleName = regexp.MustCompile(`^(backup-(interval|daily)-[0-9]+|pre-restore)\.backup\.enc$`)

type backupRecord struct {
	Reference string `json:"reference"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	Modified  int64  `json:"modified"`
}

func consoleBackupCatalog(dir string) ([]backupRecord, map[string]string, error) {
	if !filepath.IsAbs(dir) {
		return nil, nil, errInvalid
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return nil, nil, e
	}
	out := []backupRecord{}
	paths := map[string]string{}
	for _, entry := range entries {
		if !backupConsoleName.MatchString(entry.Name()) || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, e := entry.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > archiveLimit {
			continue
		}
		ref := hashText(entry.Name())
		kind := "pre-restore"
		if len(entry.Name()) > 7 && entry.Name()[:7] == "backup-" {
			kind = "scheduled"
		}
		out = append(out, backupRecord{ref, kind, info.Size(), info.ModTime().Unix()})
		paths[ref] = filepath.Join(dir, entry.Name())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified > out[j].Modified })
	if len(out) > 200 {
		out = out[:200]
	}
	return out, paths, nil
}

// Verification reads only a catalogued encrypted archive. It never restores,
// writes plaintext databases, or returns key material to the browser.
// Read only the linked Owner's local delivery receipts. A receipt is not a
// live Telegram health check and no message IDs or filenames leave the server.
func consoleBackupDelivery(ctx context.Context, dir string, sec *sql.DB, accountID int64) map[string]any {
	unavailable := map[string]any{"state": "unavailable"}
	var telegramID int64
	if sec.QueryRowContext(ctx, "SELECT coalesce(telegram_id,0) FROM admin_accounts WHERE id=? AND role='owner' AND active=1", accountID).Scan(&telegramID) != nil || telegramID <= 0 || !filepath.IsAbs(dir) {
		return unavailable
	}
	path := filepath.Join(dir, "delivery-state.sqlite3")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return unavailable
	}
	db, err := sql.Open("sqlite", sqliteURI(path, "ro"))
	if err != nil {
		return unavailable
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT kind,max(bucket) FROM deliveries WHERE owner_id=? AND bucket IS NOT NULL AND ((kind='interval' AND slot BETWEEN 0 AND 2) OR (kind='daily' AND slot BETWEEN 0 AND 6)) GROUP BY kind", telegramID)
	if err != nil {
		return unavailable
	}
	defer rows.Close()
	receipts := map[string]int64{}
	for rows.Next() {
		var kind string
		var bucket int64
		if rows.Scan(&kind, &bucket) != nil || bucket < 1 || bucket > 100000000 {
			return unavailable
		}
		period := int64(900)
		if kind == "daily" {
			period = 86400
		}
		receipts[kind] = bucket * period
	}
	if rows.Err() != nil {
		return unavailable
	}
	return map[string]any{"state": "recorded", "last_recorded": receipts}
}

func mountConsoleBackup(mux *http.ServeMux, shop, security *sql.DB, check systemActorCheck, clock func() time.Time) {
	mux.HandleFunc("GET /api/console/backups", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := check(w, r, "owner", false, false)
		if !ok {
			return
		}
		rows, _, e := consoleBackupCatalog(os.Getenv("BACKUP_DIR"))
		if e != nil {
			systemJSON(w, map[string]any{"available": false, "records": []backupRecord{}, "delivery": map[string]any{"state": "unavailable"}})
			return
		}
		systemJSON(w, map[string]any{"available": true, "records": rows, "delivery": consoleBackupDelivery(r.Context(), os.Getenv("BACKUP_DIR"), security, a.ID)})
	})
	mux.HandleFunc("POST /api/console/backups/verify", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := check(w, r, "owner", true, true)
		if !ok {
			return
		}
		select {
		case consoleBackupVerifyWork <- struct{}{}:
			defer func() { <-consoleBackupVerifyWork }()
		default:
			systemFailure(w, 429)
			return
		}
		ref := r.PostForm.Get("reference")
		_, paths, e := consoleBackupCatalog(os.Getenv("BACKUP_DIR"))
		path := paths[ref]
		if e != nil || path == "" {
			systemFailure(w, 404)
			return
		}
		key := os.Getenv("BACKUP_ENCRYPTION_KEY")
		if _, e = fernetKey(key); e != nil {
			systemFailure(w, 503)
			return
		}
		before, e := os.Lstat(path)
		if e != nil || !before.Mode().IsRegular() {
			systemFailure(w, 409)
			return
		}
		f, e := os.Open(path)
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer f.Close()
		after, e := f.Stat()
		if e != nil || !os.SameFile(before, after) {
			systemFailure(w, 409)
			return
		}
		raw, e := io.ReadAll(io.LimitReader(f, archiveLimit+1))
		if e != nil || len(raw) > archiveLimit {
			systemFailure(w, 400)
			return
		}
		manifest := map[string]string{}
		e = readBackup(key, string(raw), nil, "", manifest)
		valid := e == nil
		for name, hash := range manifest {
			found := false
			for v := range supportedSchemas[name] {
				if registeredSchemaFingerprint(name, v, hash) {
					found = true
					break
				}
			}
			if !found {
				valid = false
			}
		}
		if len(manifest) != 2 {
			valid = false
		}
		action := "backup_verified"
		if !valid {
			action = "backup_verification_failed"
		}
		e = financeTransaction(context.WithoutCancel(r.Context()), shop, func(c *sql.Conn) error { return systemAudit(context.Background(), c, a.ID, action, ref, clock()) })
		if e != nil {
			systemFailure(w, 503)
			return
		}
		if !valid {
			systemFailure(w, 400)
			return
		}
		systemJSON(w, map[string]any{"verified": true, "scope": "encryption, manifest hashes and registered schema declarations"})
	})
}
