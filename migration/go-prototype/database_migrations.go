package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const (
	pythonAdminSchema          = "d80225ba1c4ef4da4305ffbe4edc9c3fec608056b63e30acdc6b270cff032f81"
	pythonShopSchema           = "4de996cd69ac66cffe45880a56e6f94f98c5bbc5786560aa589bd835850e50c0"
	pythonShopMonitoringSchema = "c5be4bad566b41ef6725ffec5ba1912e56751fcb29e06b561adad0cbc656bd51"
)

// The Python baseline reserves no user_version. Version 1 records verified
// compatibility without adding tables to Python's backup fingerprint.
func migratePythonBaseline(ctx context.Context, db *sql.DB, want string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != 0 && version != 1 {
		return errors.New("unsupported Go database version")
	}
	rows, err := catalog(ctx, tx, "main")
	if err != nil {
		return err
	}
	fingerprint := schemaFingerprint(rows)
	knownMonitoringBaseline := want == pythonShopSchema && (version == 0 || version == 1) && fingerprint == pythonShopMonitoringSchema
	if fingerprint != want && !knownMonitoringBaseline {
		return errors.New("database schema differs from the supported Python baseline")
	}
	if version == 0 {
		if err := integrity(ctx, tx, "main"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version=1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func schemaFingerprint(rows []schemaRow) string {
	encodedRows := make([][4]any, 0, len(rows))
	for _, row := range rows {
		var statement any
		if row.SQL.Valid {
			statement = row.SQL.String
		}
		encodedRows = append(encodedRows, [4]any{row.Kind, row.Name, row.Table, statement})
	}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(encodedRows); err != nil {
		return ""
	}
	return hashText(string(bytes.TrimSuffix(data.Bytes(), []byte("\n"))))
}
