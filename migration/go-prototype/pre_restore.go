package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

// The caller must hold the maintenance lock and stop writers that do not
// participate in it. VACUUM INTO creates SQLite snapshots including WAL data.
func writePreRestore(ctx context.Context, live, output, key string, schemas map[string]string) error {
	scratch, err := os.MkdirTemp(filepath.Dir(output), ".pre-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	var payload bytes.Buffer
	archive := zip.NewWriter(&payload)
	manifest := backupMetadata{Format: 1, Kind: "pre-restore", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Databases: map[string]struct{ Schema, SHA256 string }{}}
	for _, name := range databaseNames {
		snapshot := filepath.Join(scratch, name)
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(live, name), "ro"))
		if err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, "VACUUM INTO ?", snapshot)
		db.Close()
		if err != nil {
			return err
		}
		f, err := os.Open(snapshot)
		if err != nil {
			return err
		}
		entry, err := archive.Create(name)
		if err != nil {
			f.Close()
			return err
		}
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(entry, hash), io.LimitReader(f, snapshotLimit+1))
		f.Close()
		if err != nil {
			return err
		}
		if n > snapshotLimit || payload.Len() > archiveLimit {
			return errInvalid
		}
		manifest.Databases[name] = struct{ Schema, SHA256 string }{schemas[name], hex.EncodeToString(hash.Sum(nil))}
	}
	entry, err := archive.Create("manifest.json")
	if err != nil {
		return err
	}
	if err := json.NewEncoder(entry).Encode(manifest); err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if payload.Len() > archiveLimit {
		return errInvalid
	}
	token, err := sealFernet(key, payload.Bytes(), time.Now())
	if err != nil {
		return err
	}
	if err := verifyBackup(key, token, schemas); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(scratch, "verified.enc"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, token)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(f.Name(), output); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(output))
}

func restoreOffline(ctx context.Context, live, key, token, rollbackArchive string, expected map[string]string) error {
	release, err := holdRuntime(ctx, live)
	if err != nil {
		return err
	}
	defer release()
	return runJournaledRestore(ctx, live, key, token, rollbackArchive, expected, nil, nil)
}
