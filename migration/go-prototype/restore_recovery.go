package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const restoreJournal = ".shop-restore-journal.enc"

type restoreOperation struct {
	Version            int
	ID                 string
	Incoming, Rollback string
	Before, After      pairEvidence
	TargetVersions     [2]int
	Result             string
}

func (op restoreOperation) classify(live pairEvidence) string {
	if live == op.Before && live == op.After {
		return "unchanged"
	}
	if live == op.Before {
		return "rolled-back"
	}
	if live == op.After {
		return "committed"
	}
	if op.After[0] != "" && op.After[1] != "" &&
		(live == (pairEvidence{op.Before[0], op.After[1]}) || live == (pairEvidence{op.After[0], op.Before[1]})) {
		return "partial"
	}
	return "ambiguous"
}

func readLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, errInvalid
	}
	value, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(value)) > max {
		return nil, errInvalid
	}
	return value, nil
}

func writeRestoreOperation(dir, key string, op restoreOperation) error {
	payload, err := json.Marshal(op)
	if err != nil {
		return err
	}
	token, err := sealFernet(key, payload, time.Now())
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".restore-journal-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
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
	if err := os.Rename(f.Name(), filepath.Join(dir, restoreJournal)); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func verifyRestoreArchive(ctx context.Context, live, key, token string, schemas map[string]string) (pairEvidence, error) {
	stage, err := os.MkdirTemp(live, ".restore-evidence-")
	if err != nil {
		return pairEvidence{}, err
	}
	defer os.RemoveAll(stage)
	if _, err := stageRegisteredBackup(ctx, stage, key, token, schemas); err != nil {
		return pairEvidence{}, err
	}
	return directoryEvidence(ctx, stage, "ro")
}

func runJournaledRestore(ctx context.Context, live, key, token, rollback string, schemas map[string]string, beforeCommit, afterCommit func() error) error {
	if err := checkRestoreState(live); err != nil {
		return err
	}
	if _, err := verifyRestoreArchive(ctx, live, key, token, schemas); err != nil {
		return fmt.Errorf("intended restore archive could not be verified: %w", err)
	}
	livePair, err := registeredPair(ctx, live, true)
	if err != nil {
		return err
	}
	liveSchemas := pairFingerprints(livePair)
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	op := restoreOperation{Version: 2, ID: hex.EncodeToString(id[:]), Incoming: hashText(token), TargetVersions: [2]int{livePair["shop.sqlite3"].version, livePair["admin.sqlite3"].version}}
	err = restoreTransaction(ctx, live, key, token, schemas, func() error {
		if err := writePreRestore(ctx, live, rollback, key, liveSchemas); err != nil {
			return err
		}
		old, err := readLimited(rollback, archiveLimit)
		if err != nil {
			return err
		}
		op.Rollback = hashText(string(old))
		op.Before, err = verifyRestoreArchive(ctx, live, key, string(old), liveSchemas)
		if err != nil {
			return err
		}
		if err := writeRestoreOperation(live, key, op); err != nil {
			return err
		}
		return markRestoreOperation(live, op.ID)
	}, nil, nil, false, func(conn *sql.Conn) error {
		return matchRestoreEvidence(ctx, conn, op.Before)
	}, func(conn *sql.Conn) error {
		for i, alias := range []string{"main", "accounts"} {
			var err error
			op.After[i], err = databaseEvidence(ctx, conn, alias)
			if err != nil {
				return err
			}
		}
		if err := writeRestoreOperation(live, key, op); err != nil {
			return err
		}
		if beforeCommit != nil {
			return beforeCommit()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if afterCommit != nil {
		if err := afterCommit(); err != nil {
			return err
		}
	}
	actual, err := directoryEvidence(ctx, live, "ro")
	if err != nil || actual != op.After {
		return errors.New("restore committed without matching post-commit evidence; recovery required")
	}
	return completeRestoreOperation(live, key, op, "committed")
}

func matchRestoreEvidence(ctx context.Context, conn *sql.Conn, expected pairEvidence) error {
	for i, alias := range []string{"main", "accounts"} {
		value, err := databaseEvidence(ctx, conn, alias)
		if err != nil || value != expected[i] {
			return errors.New("database pair differs from the verified restore evidence")
		}
	}
	return nil
}

func completeRestoreOperation(dir, key string, op restoreOperation, result string) error {
	op.Result = result
	if err := writeRestoreOperation(dir, key, op); err != nil {
		return err
	}
	receipt := filepath.Join(dir, ".restore-receipt-"+op.ID+".enc")
	if err := os.Link(filepath.Join(dir, restoreJournal), receipt); errors.Is(err, os.ErrExist) {
		old, readErr := readLimited(receipt, 8192)
		plain, openErr := openFernet(key, string(old), 8192)
		var previous restoreOperation
		if readErr != nil || openErr != nil || json.Unmarshal(plain, &previous) != nil || previous != op {
			return errors.New("existing operation receipt does not match recovery decision")
		}
	} else if err != nil {
		return err
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	return finishRestoreActivation(dir)
}

// The caller holds the shared runtime guard exclusively. Dry-run only reads
// live databases; a write-enabled recovery may let SQLite replay hot journals.
func reconcileRestore(ctx context.Context, dir, key, incoming, rollback string, apply bool, confirm func(string) bool) (string, error) {
	return reconcileWithHook(ctx, dir, key, incoming, rollback, apply, confirm, nil)
}

func reconcileWithHook(ctx context.Context, dir, key, incoming, rollback string, apply bool, confirm func(string) bool, betweenDatabases func() error) (string, error) {
	record, err := readLimited(filepath.Join(dir, restoreJournal), 8192)
	if err != nil {
		return "unresolved", errors.New("restore journal missing or unreadable; retain marker and locate operation records")
	}
	payload, err := openFernet(key, string(record), 8192)
	var op restoreOperation
	if err != nil || json.Unmarshal(payload, &op) != nil || (op.Version != 1 && op.Version != 2) || len(op.ID) != 32 || op.Before[0] == "" || op.Before[1] == "" {
		return "unresolved", errors.New("restore journal authentication failed; verify recovery key and journal")
	}
	if _, err := hex.DecodeString(op.ID); err != nil {
		return "unresolved", errors.New("invalid restore operation identifier")
	}
	markerErr := checkRestoreState(dir)
	if markerErr == nil {
		if op.Result != "" {
			return op.ID + " already resolved: " + op.Result, nil
		}
		return op.ID + " no activation marker", nil
	}
	marker, err := readLimited(filepath.Join(dir, restoreMarker), 32)
	if err != nil || string(marker) != op.ID {
		return op.ID + " unresolved", errors.New("restore marker has no matching operation journal; retain marker")
	}
	if hashText(incoming) != op.Incoming || hashText(rollback) != op.Rollback {
		return op.ID + " unresolved", errors.New("supply the exact intended restore archive and encrypted pre-restore backup")
	}
	if _, err := verifyRestoreArchive(ctx, dir, key, incoming, nil); err != nil {
		return op.ID + " unresolved", errors.New("intended restore archive could not be verified")
	}
	before, err := verifyRestoreArchive(ctx, dir, key, rollback, nil)
	if err != nil || before != op.Before {
		return op.ID + " unresolved", errors.New("pre-restore backup could not be verified")
	}
	mode := "ro"
	if apply {
		if confirm == nil || !confirm("inspect SQLite journals and reconcile operation "+op.ID) {
			return op.ID + " cancelled", nil
		}
		mode = "rw"
	}
	actual, err := directoryEvidence(ctx, dir, mode)
	if err != nil {
		return op.ID + " unresolved", errors.New("database evidence unavailable; keep services stopped and inspect SQLite journals")
	}
	current, err := registeredPair(ctx, dir, false)
	if err != nil || (op.Version == 2 && op.TargetVersions != [2]int{current["shop.sqlite3"].version, current["admin.sqlite3"].version}) {
		return op.ID + " ambiguous", errors.New("live schema versions do not match the recorded restore pair")
	}
	status := op.classify(actual)
	if status == "unchanged" && (op.Result == "committed" || op.Result == "rolled-back") {
		status = op.Result
	}
	if status == "ambiguous" {
		return op.ID + " ambiguous", errors.New("live contents do not match the operation; preserve both databases and archives for offline investigation")
	}
	if !apply {
		return op.ID + " " + status, nil
	}
	if status == "partial" {
		if !confirm("roll back both recognized databases for operation " + op.ID) {
			return op.ID + " partial; rollback cancelled", nil
		}
		if err := restoreTransaction(ctx, dir, key, rollback, nil, nil, betweenDatabases, nil, true, func(conn *sql.Conn) error {
			return matchRestoreEvidence(ctx, conn, actual)
		}, func(conn *sql.Conn) error {
			return matchRestoreEvidence(ctx, conn, op.Before)
		}); err != nil {
			return op.ID + " unresolved", fmt.Errorf("verified rewind failed: %w", err)
		}
		if actual, err := directoryEvidence(ctx, dir, "ro"); err != nil || actual != op.Before {
			return op.ID + " unresolved", errors.New("database pair did not match rollback evidence after commit")
		}
		status = "rolled-back"
	}
	if err := completeRestoreOperation(dir, key, op, status); err != nil {
		return op.ID + " unresolved", err
	}
	return op.ID + " " + status, nil
}
