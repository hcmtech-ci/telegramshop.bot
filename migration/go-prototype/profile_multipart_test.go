package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// Exercises the same multipart endpoint used by the image editor.
func TestProfileMultipartPersistence(t *testing.T) {
	_, shop, admin := monitoringFixture(t)
	ctx := context.Background()
	if err := migrateSystemSettings(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("DELETE FROM account_factors WHERE account_id=(SELECT id FROM admin_accounts WHERE username='fixture-admin')"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sec := securityStore{db: admin}
	owner, err := sec.login(ctx, "fixture-owner", "fixture-only-owner", "", now)
	if err != nil {
		t.Fatal(err)
	}
	other, err := sec.login(ctx, "fixture-admin", "fixture-only-admin", "", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{owner, other} {
		if _, err = admin.Exec("INSERT INTO admin_security_events(account_id,action,created_at) SELECT account_id,?,? FROM admin_sessions WHERE token_hash=?", financeReauthEvent(token), now.Unix(), hashText(token)); err != nil {
			t.Fatal(err)
		}
	}
	const origin = "https://fixture.example.test"
	mux := http.NewServeMux()
	mountConsoleSystem(mux, sec, shop, origin, func() time.Time { return now }, "")
	call := func(method, path, token string, body []byte, ctype string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Origin", origin)
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	img.Set(2, 2, color.RGBA{R: 255, A: 255})
	var picture bytes.Buffer
	if err = png.Encode(&picture, img); err != nil {
		t.Fatal(err)
	}
	upload := func(data []byte) int {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		for k, v := range map[string]string{"csrf": csrfValue(owner), "display_name": "Synthetic Owner", "avatar_mode": "replace"} {
			if err := m.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
		f, e := m.CreateFormFile("avatar_file", "synthetic.png")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(data); e != nil {
			t.Fatal(e)
		}
		if e = m.Close(); e != nil {
			t.Fatal(e)
		}
		return call("POST", "/api/console/profile", owner, b.Bytes(), m.FormDataContentType()).Code
	}
	if code := upload(picture.Bytes()); code != 204 {
		t.Fatalf("upload: %d", code)
	}
	first := call("GET", "/api/console/profile/avatar", owner, nil, "")
	if first.Code != 200 || first.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("read: %d", first.Code)
	}
	if code := upload([]byte("<svg/>")); code != 400 {
		t.Fatalf("invalid: %d", code)
	}
	next := call("GET", "/api/console/profile/avatar", owner, nil, "")
	if next.Code != 200 || !bytes.Equal(first.Body.Bytes(), next.Body.Bytes()) {
		t.Fatal("failed upload changed saved image")
	}
	if code := call("GET", "/api/console/profile/avatar", other, nil, "").Code; code != 404 {
		t.Fatalf("cross-account: %d", code)
	}
	form := url.Values{"csrf": {csrfValue(owner)}, "display_name": {"Synthetic Owner"}, "avatar_mode": {"remove"}}
	if code := call("POST", "/api/console/profile", owner, []byte(form.Encode()), "application/x-www-form-urlencoded").Code; code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if code := call("GET", "/api/console/profile/avatar", owner, nil, "").Code; code != 404 {
		t.Fatalf("removed: %d", code)
	}
}
