package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestMiniSessionAndIsolation(t *testing.T) {
	shop, adminPath := automationV18Fixture(t)
	_ = adminPath
	ctx := context.Background()
	if err := migrateBotSettings(ctx, shop); err != nil {
		t.Fatal(err)
	}
	source, _ := copyFixture(t)
	var fixture struct {
		Key string `json:"key"`
	}
	_ = source
	// A synthetic Fernet key, never a production credential.
	fixture.Key = "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA="
	const bot = "synthetic-mini-token"
	const origin = "https://mini.example.test"
	now := time.Now().UTC()
	mux := http.NewServeMux()
	store := financeStore{shop: shop, security: securityStore{key: fixture.Key}}
	mountCustomerFinance(mux, store, bot, func() time.Time { return now }, panelStore{}, nil, nil, origin+"/mini")
	mountMiniCustomer(mux, store, bot, origin, func() time.Time { return now }, panelStore{}, nil, nil)
	raw := automationInitData(bot, 41, now)
	call := func(method, path, assertion, session, csrf, requestOrigin, body, contentType string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("X-Telegram-Init-Data", assertion)
		r.Header.Set("X-Mini-Session", session)
		r.Header.Set("X-CSRF-Token", csrf)
		if requestOrigin != "" {
			r.Header.Set("Origin", requestOrigin)
		}
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/api/mini/wallet", raw, "", "", "", "", ""); w.Code != 401 {
		t.Fatal("missing session", w.Code)
	}
	w := call("GET", "/api/mini/session", raw, "", "", "", "", "")
	if w.Code != 200 {
		t.Fatal("bootstrap", w.Code, w.Body.String())
	}
	var session struct {
		Token string `json:"session_token"`
		CSRF  string `json:"csrf_token"`
		ID    string `json:"telegram_id"`
	}
	if json.Unmarshal(w.Body.Bytes(), &session) != nil || session.Token == "" || session.ID != "41" {
		t.Fatal("invalid session")
	}
	if w := call("GET", "/api/mini/session", raw, "", "", "", "", ""); w.Code != 401 {
		t.Fatal("assertion replay accepted", w.Code)
	}
	other := automationInitData(bot, 42, now)
	if w := call("GET", "/api/mini/wallet", other, session.Token, session.CSRF, "", "", ""); w.Code != 401 {
		t.Fatal("cross customer session", w.Code)
	}
	if w := call("POST", "/api/mini/checkout", raw, session.Token, "", origin, "", "application/x-www-form-urlencoded"); w.Code != 403 {
		t.Fatal("missing csrf", w.Code)
	}
	if w := call("POST", "/api/mini/checkout", raw, session.Token, session.CSRF, "https://evil.example", "", "application/x-www-form-urlencoded"); w.Code != 403 {
		t.Fatal("bad origin", w.Code)
	}
	if w := call("POST", "/api/customer/checkout", raw, session.Token, "", origin, "", "application/x-www-form-urlencoded"); w.Code != 403 {
		t.Fatal("direct route bypass", w.Code)
	}
	if w := call("GET", "/api/mini/wallet", raw, session.Token, session.CSRF, "", "", ""); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("wallet", w.Code)
	}
	form := url.Values{"body": {"Synthetic question"}, "idempotency_key": {"synthetic_message_0001"}}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range form {
		_ = mw.WriteField(k, v[0])
	}
	file, _ := mw.CreateFormFile("image", "test.png")
	im := image.NewRGBA(image.Rect(0, 0, 2, 2))
	im.Set(0, 0, color.White)
	_ = png.Encode(file, im)
	_ = mw.Close()
	for i := 0; i < 2; i++ {
		w = call("POST", "/api/mini/support", raw, session.Token, session.CSRF, origin, body.String(), mw.FormDataContentType())
		if w.Code != 200 {
			t.Fatal("support", w.Code, w.Body.String())
		}
	}
	var count int
	if shop.QueryRow("SELECT count(*) FROM support_messages WHERE customer_id=41 AND reply_nonce='mini-support:41:synthetic_message_0001'").Scan(&count) != nil || count != 1 {
		t.Fatal("duplicate support message", count)
	}
	if w := call("GET", "/api/mini/support/1/image", other, session.Token, session.CSRF, "", "", ""); w.Code != 401 {
		t.Fatal("image isolation", w.Code)
	}
	otherSession := call("GET", "/api/mini/session", other, "", "", "", "", "")
	if otherSession.Code != 200 {
		t.Fatal("second session", otherSession.Code)
	}
	var second struct {
		Token string `json:"session_token"`
	}
	if json.Unmarshal(otherSession.Body.Bytes(), &second) != nil {
		t.Fatal("second session decode")
	}
	var messageID int64
	if shop.QueryRow("SELECT id FROM support_messages WHERE reply_nonce='mini-support:41:synthetic_message_0001'").Scan(&messageID) != nil {
		t.Fatal("message missing")
	}
	if w := call("GET", "/api/mini/support/"+intText(messageID)+"/image", other, second.Token, "", "", "", ""); w.Code != 404 {
		t.Fatal("cross-customer attachment", w.Code)
	}
	if _, err := shop.Exec("INSERT INTO kbzpay_accounts(name,account_number,instructions,active) VALUES('Synthetic mini account','00000','Test',1)"); err != nil {
		t.Fatal(err)
	}
	var account int64
	if shop.QueryRow("SELECT id FROM kbzpay_accounts WHERE name='Synthetic mini account'").Scan(&account) != nil {
		t.Fatal("account missing")
	}
	var top bytes.Buffer
	tw := multipart.NewWriter(&top)
	_ = tw.WriteField("account_id", intText(account))
	_ = tw.WriteField("amount_mmk", "1000")
	_ = tw.WriteField("idempotency_key", "synthetic_topup_0001")
	tf, _ := tw.CreateFormFile("image", "proof.png")
	_ = png.Encode(tf, im)
	_ = tw.Close()
	for i := 0; i < 2; i++ {
		w = call("POST", "/api/mini/topups", raw, session.Token, session.CSRF, origin, top.String(), tw.FormDataContentType())
		if w.Code != 200 {
			t.Fatal("topup", w.Code, w.Body.String())
		}
	}
	if shop.QueryRow("SELECT count(*) FROM topups WHERE user_id=41 AND checkout_token='go-mini-topup:41:synthetic_topup_0001'").Scan(&count) != nil || count != 1 {
		t.Fatal("duplicate topup", count)
	}
	var proof string
	if shop.QueryRow("SELECT proof_file FROM topups WHERE user_id=41 AND checkout_token='go-mini-topup:41:synthetic_topup_0001'").Scan(&proof) != nil || !strings.HasPrefix(proof, miniImagePrefix) {
		t.Fatal("unencrypted proof")
	}

	now = now.Add(6 * time.Minute)
	if w := call("GET", "/api/mini/wallet", raw, session.Token, session.CSRF, "", "", ""); w.Code != 401 {
		t.Fatal("expired assertion", w.Code)
	}
}

func TestMiniImageValidation(t *testing.T) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	f, _ := mw.CreateFormFile("image", "bad.png")
	_, _ = f.Write([]byte("<svg>bad</svg>"))
	_ = mw.Close()
	r := httptest.NewRequest("POST", "/", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	if r.ParseMultipartForm(3<<20) != nil {
		t.Fatal("parse")
	}
	defer r.MultipartForm.RemoveAll()
	if _, err := miniImage(r); err == nil {
		t.Fatal("unsafe image accepted")
	}
}
