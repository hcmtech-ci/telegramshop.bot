package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
)

type pairEvidence [2]string

// Hash the catalog, typed row values and sequences. Physical page order,
// VACUUM, and rollback journal metadata do not identify an operation.
func databaseEvidence(ctx context.Context, db queryer, alias string) (string, error) {
	if err := integrity(ctx, db, alias); err != nil {
		return "", err
	}
	objects, err := catalog(ctx, db, alias)
	if err != nil || len(objects) == 0 {
		return "", errInvalid
	}
	h := sha256.New()
	encode := json.NewEncoder(h)
	if err := encode.Encode(objects); err != nil {
		return "", err
	}
	for _, object := range objects {
		if object.Kind != "table" {
			continue
		}
		if err := hashTable(ctx, db, alias, object.Name, encode); err != nil {
			return "", err
		}
	}
	rows, err := db.QueryContext(ctx, "SELECT 1 FROM "+alias+".sqlite_schema WHERE name='sqlite_sequence'")
	if err != nil {
		return "", err
	}
	hasSequence := rows.Next()
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil {
		return "", rowErr
	}
	if hasSequence {
		if err := hashTable(ctx, db, alias, "sqlite_sequence", encode); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashTable(ctx context.Context, db queryer, alias, table string, encode *json.Encoder) error {
	name := alias + "." + quoteIdentifier(table)
	empty, err := db.QueryContext(ctx, "SELECT * FROM "+name+" LIMIT 0")
	if err != nil {
		return err
	}
	columns, err := empty.Columns()
	empty.Close()
	if err != nil {
		return err
	}
	order := make([]string, 0, len(columns)*2)
	for _, column := range columns {
		quoted := quoteIdentifier(column)
		order = append(order, "typeof("+quoted+")", quoted+" COLLATE BINARY")
	}
	if err := encode.Encode(table); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, "SELECT * FROM "+name+" ORDER BY "+strings.Join(order, ","))
	if err != nil {
		return err
	}
	defer rows.Close()
	values := make([]any, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		for _, value := range values {
			// Track the SQL value type. JSON alone would conflate BLOB and TEXT.
			if err := encode.Encode(typedEvidence(value)); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

func typedEvidence(value any) [2]any {
	switch v := value.(type) {
	case nil:
		return [2]any{"null", nil}
	case []byte:
		return [2]any{"blob", v}
	case string:
		return [2]any{"text", []byte(v)}
	case float64:
		return [2]any{"real", v}
	default:
		return [2]any{"integer", v}
	}
}

func directoryEvidence(ctx context.Context, dir, mode string) (result pairEvidence, err error) {
	for i, name := range databaseNames {
		db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, name), mode))
		if err != nil {
			return result, err
		}
		result[i], err = databaseEvidence(ctx, db, "main")
		db.Close()
		if err != nil {
			return result, err
		}
	}
	return result, nil
}
