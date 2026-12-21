package main

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/scrypt"
)

// The vectors are generated locally by the Python fixture script.
func TestPythonCompatibility(t *testing.T) {
	dir := os.Getenv("SHOP_FIXTURE_DIR")
	if dir == "" {
		t.Skip("generate isolated Python fixtures first")
	}
	var fixture struct{ Password, Hash, Key, Token string }
	source, err := os.ReadFile(filepath.Join(dir, "vector.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(source, &fixture); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(fixture.Hash, ":")
	if len(parts) != 3 || parts[0] != "scrypt-v1" {
		t.Fatal("unexpected hash format")
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	result, err := scrypt.Key([]byte(fixture.Password), salt, 1<<17, 8, 1, 32)
	if err != nil || hex.EncodeToString(result) != parts[2] {
		t.Fatal("password hash mismatch")
	}
	key, err := base64.URLEncoding.DecodeString(fixture.Key)
	if err != nil || len(key) != 32 {
		t.Fatal("bad fixture key")
	}
	token, err := base64.URLEncoding.DecodeString(fixture.Token)
	if err != nil || len(token) < 73 || token[0] != 0x80 {
		t.Fatal("bad fixture token")
	}
	end := len(token) - 32
	mac := hmac.New(sha256.New, key[:16])
	mac.Write(token[:end])
	if !hmac.Equal(mac.Sum(nil), token[end:]) {
		t.Fatal("authentication failed")
	}
	block, err := aes.NewCipher(key[16:])
	if err != nil {
		t.Fatal(err)
	}
	data := append([]byte(nil), token[25:end]...)
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		t.Fatal("invalid ciphertext length")
	}
	cipher.NewCBCDecrypter(block, token[9:25]).CryptBlocks(data, data)
	pad := int(data[len(data)-1])
	if pad < 1 || pad > aes.BlockSize || !bytes.Equal(data[len(data)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		t.Fatal("invalid padding")
	}
	z, err := zip.NewReader(bytes.NewReader(data[:len(data)-pad]), int64(len(data)-pad))
	if err != nil || len(z.File) != 3 {
		t.Fatal("invalid backup fixture")
	}
	manifest, err := z.Open("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	defer manifest.Close()
	var m struct {
		Format    int
		Databases map[string]struct{ SHA256 string }
	}
	if err := json.NewDecoder(manifest).Decode(&m); err != nil || m.Format != 1 || len(m.Databases) != 2 {
		t.Fatal("manifest mismatch")
	}
	for _, name := range []string{"shop.sqlite3", "admin.sqlite3"} {
		f, err := z.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if hex.EncodeToString(h.Sum(nil)) != m.Databases[name].SHA256 {
			t.Fatal("snapshot checksum mismatch")
		}
	}
	db, err := sql.Open("sqlite", filepath.ToSlash(filepath.Join(dir, "shop.sqlite3")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var balance int
	if err := db.QueryRow("SELECT balance FROM users WHERE id = 1").Scan(&balance); err != nil || balance != 2000 {
		t.Fatal("Python SQLite fixture unreadable")
	}
}

func BenchmarkWalletRead(b *testing.B) {
	db, err := sql.Open("sqlite", filepath.Join(b.TempDir(), "benchmark.sqlite3"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE users(id INTEGER PRIMARY KEY,balance INTEGER); INSERT INTO users VALUES(1,2000)"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var balance int
		if err := db.QueryRow("SELECT balance FROM users WHERE id=1").Scan(&balance); err != nil {
			b.Fatal(err)
		}
	}
}
