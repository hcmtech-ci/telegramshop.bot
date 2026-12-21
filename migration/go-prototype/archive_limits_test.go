package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestBackupDecompressionLimit(t *testing.T) {
	key := strings.Repeat("A", 43) + "=" // Synthetic all-zero key.
	schemas := map[string]string{"shop.sqlite3": pythonShopSchema, "admin.sqlite3": pythonAdminSchema}
	for _, size := range []int{32 << 20, snapshotLimit + 1} {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		m := backupMetadata{Format: 1, Kind: "daily", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Databases: map[string]struct{ Schema, SHA256 string }{}}
		for _, name := range databaseNames {
			entry, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			if name == "shop.sqlite3" {
				n = size
			}
			hash := sha256.New()
			writer := io.MultiWriter(entry, hash)
			chunk := make([]byte, 1<<20)
			for n > 0 {
				length := min(n, len(chunk))
				if _, err := writer.Write(chunk[:length]); err != nil {
					t.Fatal(err)
				}
				n -= length
			}
			m.Databases[name] = struct{ Schema, SHA256 string }{schemas[name], hex.EncodeToString(hash.Sum(nil))}
		}
		manifest, err := zw.Create("manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(manifest).Encode(m); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		token, err := sealFernet(key, buf.Bytes(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := verifyBackup(key, token, schemas); (err == nil) != (size <= snapshotLimit) {
			t.Fatalf("unexpected result for %d expanded bytes: %v", size, err)
		}
	}
}
