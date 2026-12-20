package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleCode(secret string, now time.Time) string {
	key, _ := base32.StdEncoding.DecodeString(secret)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(now.Unix()/30))
	h := hmac.New(sha1.New, key)
	h.Write(counter[:])
	data := h.Sum(nil)
	i := data[len(data)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(data[i:i+4])&0x7fffffff)%1000000)
}

func TestMissingAdminPolicyFailsClosed(t *testing.T) {
	source, dir := copyFixture(t)
	var config struct{ Key string }
	raw, err := os.ReadFile(filepath.Join(source, "phaseb.json"))
	if err != nil || json.Unmarshal(raw, &config) != nil {
		t.Fatal("missing fixture metadata")
	}
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw")+"&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, now := context.Background(), time.Unix(59, 0)
	store := securityStore{db, config.Key}
	token, err := store.login(ctx, "fixture-admin", "fixture-only-admin", "287082", time.Unix(59, 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM admin_security_policy WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	actor, err := store.session(ctx, token, now)
	if err != nil || actor.allows("wallet") || !actor.Required {
		t.Fatal("missing policy allowed an existing admin session")
	}
	if _, err := store.telegramActor(ctx, 902); err == nil {
		t.Fatal("missing policy allowed Telegram admin access")
	}
	factor, err := readFactorSession(ctx, db, token, now)
	if err != nil || !factor.Required {
		t.Fatal("missing policy did not require a factor")
	}
}

func TestHTTPFactorAndOwnerControls(t *testing.T) {
	source, dir := copyFixture(t)
	var config struct{ Key string }
	jsonPath := filepath.Join(source, "phaseb.json")
	bytes, err := os.ReadFile(jsonPath)
	if err != nil || json.Unmarshal(bytes, &config) != nil {
		t.Fatal("missing fixture metadata")
	}
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, "admin.sqlite3"), "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	const origin = "https://admin.example.test"
	store := securityStore{db, config.Key}
	api := securityAPI(store, origin, nil, func() time.Time { return now })
	call := func(path string, fields url.Values, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		if cookie != nil {
			mac := hmac.New(sha256.New, []byte(cookie.Value))
			mac.Write([]byte("shop-settings-write-v1"))
			fields.Set("csrf", hex.EncodeToString(mac.Sum(nil)))
		}
		req := httptest.NewRequest("POST", origin+path, strings.NewReader(fields.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		api.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s got %d; want %d", path, out.Code, want)
		}
		return out
	}
	login := func(want int) *httptest.ResponseRecorder {
		return call("/login", url.Values{"username": {"fixture-owner"}, "password": {"fixture-only-owner"}}, nil, want)
	}
	cookie := login(204).Result().Cookies()[0]
	start := call("/api/security/enroll", url.Values{"password": {"fixture-only-owner"}}, cookie, 200)
	var pending struct{ Secret string }
	if json.Unmarshal(start.Body.Bytes(), &pending) != nil || pending.Secret == "" {
		t.Fatal("no enrollment key")
	}
	qr := httptest.NewRequest("GET", origin+"/api/security/qr", nil)
	qr.AddCookie(cookie)
	image := httptest.NewRecorder()
	api.ServeHTTP(image, qr)
	if image.Code != 200 || !strings.HasPrefix(image.Body.String(), "\x89PNG") {
		t.Fatal("authenticated enrollment QR unavailable")
	}
	enrolled := call("/api/security/confirm", url.Values{"factor": {sampleCode(pending.Secret, now)}}, cookie, 200)
	cookie = enrolled.Result().Cookies()[0]
	var completed struct{ Codes []string }
	if json.Unmarshal(enrolled.Body.Bytes(), &completed) != nil || len(completed.Codes) != 8 {
		t.Fatal("no recovery codes")
	}
	login(401)
	now = now.Add(6 * time.Minute)
	call("/api/owner/policy", url.Values{"required": {"1"}}, cookie, 403)
	rotated := call("/api/security/reauthenticate", url.Values{"password": {"fixture-only-owner"}, "factor": {completed.Codes[0]}}, cookie, 200)
	previous := cookie
	cookie = rotated.Result().Cookies()[0]
	if _, err := store.session(context.Background(), previous.Value, now); err == nil {
		t.Fatal("session did not rotate")
	}
	call("/api/owner/policy", url.Values{"required": {"1"}}, cookie, 204)
	var target int64
	if err := db.QueryRow("SELECT id FROM admin_accounts WHERE role='admin'").Scan(&target); err != nil {
		t.Fatal(err)
	}
	call("/api/owner/telegram", url.Values{"account": {fmt.Sprint(target)}}, cookie, 204)
	if _, err := store.telegramActor(context.Background(), 902); err == nil {
		t.Fatal("unlink did not revoke Telegram permissions")
	}
	call("/api/owner/deactivate", url.Values{"account": {fmt.Sprint(target)}}, cookie, 204)
	call("/api/security/disable", url.Values{"password": {"fixture-only-owner"}, "factor": {completed.Codes[0]}}, cookie, 403)
	call("/api/security/disable", url.Values{"password": {"fixture-only-owner"}, "factor": {completed.Codes[1]}}, cookie, 200)
	login(204)
}
