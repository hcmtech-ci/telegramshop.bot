package main

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

const archiveLimit = 49_000_000
const snapshotLimit = 512 * 1024 * 1024

var errInvalid = errors.New("invalid credential or archive")

func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, ":")
	if len(parts) != 3 || parts[0] != "scrypt-v1" || len(parts[1]) != 32 || len(parts[2]) != 64 || len(password) > 512 {
		return false
	}
	salt, e1 := hex.DecodeString(parts[1])
	expected, e2 := hex.DecodeString(parts[2])
	if e1 != nil || e2 != nil {
		return false
	}
	actual, err := scrypt.Key([]byte(password), salt, 1<<17, 8, 1, 32)
	return err == nil && subtle.ConstantTimeCompare(actual, expected) == 1
}

func fernetKey(encoded string) ([]byte, error) {
	key, err := base64.URLEncoding.Strict().DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(key) != 32 {
		return nil, errInvalid
	}
	return key, nil
}

func openFernet(encodedKey, token string, limit int) ([]byte, error) {
	key, err := fernetKey(encodedKey)
	if err != nil || len(token) > limit {
		return nil, errInvalid
	}
	data, err := base64.URLEncoding.Strict().DecodeString(token)
	if err != nil || len(data) < 73 || data[0] != 0x80 {
		return nil, errInvalid
	}
	end := len(data) - 32
	mac := hmac.New(sha256.New, key[:16])
	mac.Write(data[:end])
	if !hmac.Equal(mac.Sum(nil), data[end:]) {
		return nil, errInvalid
	}
	payload := data[25:end]
	if len(payload)%aes.BlockSize != 0 {
		return nil, errInvalid
	}
	block, _ := aes.NewCipher(key[16:])
	cipher.NewCBCDecrypter(block, data[9:25]).CryptBlocks(payload, payload)
	pad := int(payload[len(payload)-1])
	if pad < 1 || pad > aes.BlockSize || !bytes.Equal(payload[len(payload)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return nil, errInvalid
	}
	return payload[:len(payload)-pad], nil
}

func sealFernet(encodedKey string, payload []byte, now time.Time) (string, error) {
	key, err := fernetKey(encodedKey)
	if err != nil {
		return "", err
	}
	pad := aes.BlockSize - len(payload)%aes.BlockSize
	token := make([]byte, 25+len(payload)+pad+32)
	token[0] = 0x80
	binary.BigEndian.PutUint64(token[1:9], uint64(now.Unix()))
	if _, err := rand.Read(token[9:25]); err != nil {
		return "", err
	}
	body := token[25 : len(token)-32]
	copy(body, payload)
	for i := len(payload); i < len(body); i++ {
		body[i] = byte(pad)
	}
	block, _ := aes.NewCipher(key[16:])
	cipher.NewCBCEncrypter(block, token[9:25]).CryptBlocks(body, body)
	mac := hmac.New(sha256.New, key[:16])
	mac.Write(token[:len(token)-32])
	copy(token[len(token)-32:], mac.Sum(nil))
	return base64.URLEncoding.EncodeToString(token), nil
}

func totpCounter(secret, code string, now time.Time, last int64) (int64, bool) {
	key, err := base32.StdEncoding.DecodeString(secret)
	if err != nil || len(code) != 6 {
		return 0, false
	}
	step := now.Unix() / 30
	for _, n := range []int64{step, step - 1, step + 1} {
		if n <= last || n < 0 {
			continue
		}
		var counter [8]byte
		binary.BigEndian.PutUint64(counter[:], uint64(n))
		mac := hmac.New(sha1.New, key)
		mac.Write(counter[:])
		sum := mac.Sum(nil)
		offset := sum[len(sum)-1] & 15
		value := (binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff) % 1000000
		if subtle.ConstantTimeCompare([]byte(code), []byte(fmt.Sprintf("%06d", value))) == 1 {
			return n, true
		}
	}
	return 0, false
}

type backupMetadata struct {
	Format    int
	Kind      string
	CreatedAt string `json:"created_at"`
	Databases map[string]struct {
		Schema string
		SHA256 string
	}
}

func verifyBackup(key, token string, expectedSchemas map[string]string) error {
	return inspectBackup(key, token, expectedSchemas, "")
}

func inspectBackup(key, token string, expectedSchemas map[string]string, stage string) error {
	return readBackup(key, token, expectedSchemas, stage, nil)
}

func readBackup(key, token string, expectedSchemas map[string]string, stage string, actual map[string]string) error {
	payload, err := openFernet(key, token, archiveLimit)
	if err != nil {
		return err
	}
	z, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil || len(z.File) != 3 {
		return errInvalid
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		if files[f.Name] != nil || (f.Name != "manifest.json" && f.Name != "shop.sqlite3" && f.Name != "admin.sqlite3") || !f.Mode().IsRegular() {
			return errInvalid
		}
		files[f.Name] = f
	}
	manifest := files["manifest.json"]
	if manifest == nil || manifest.UncompressedSize64 > 8192 {
		return errInvalid
	}
	reader, err := manifest.Open()
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(reader, 8193))
	reader.Close()
	var m backupMetadata
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &m) != nil || m.Format != 1 || len(m.Databases) != 2 || (actual == nil && len(expectedSchemas) != 2) {
		return errInvalid
	}
	if m.Kind != "interval" && m.Kind != "daily" && m.Kind != "pre-restore" {
		return errInvalid
	}
	if _, err = time.Parse(time.RFC3339Nano, m.CreatedAt); err != nil {
		return errInvalid
	}
	for _, name := range []string{"shop.sqlite3", "admin.sqlite3"} {
		f := files[name]
		record, ok := m.Databases[name]
		if f == nil || f.UncompressedSize64 > snapshotLimit || !ok || len(record.Schema) != 64 || (expectedSchemas != nil && record.Schema != expectedSchemas[name]) {
			return errInvalid
		}
		if actual != nil {
			actual[name] = record.Schema
		}
		reader, err := f.Open()
		if err != nil {
			return err
		}
		hash := sha256.New()
		var dest io.Writer = hash
		var target *os.File
		if stage != "" {
			target, err = os.OpenFile(filepath.Join(stage, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				reader.Close()
				return err
			}
			dest = io.MultiWriter(hash, target)
		}
		size, err := io.Copy(dest, io.LimitReader(reader, snapshotLimit+1))
		reader.Close()
		if target != nil {
			closeErr := target.Close()
			if err == nil {
				err = closeErr
			}
		}
		if err != nil || size > snapshotLimit || hex.EncodeToString(hash.Sum(nil)) != record.SHA256 {
			return errInvalid
		}
	}
	return nil
}
