package main

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func mountMiniRecords(register miniRegister, store financeStore, token string, clock func() time.Time, provision provisionRemote) {
	register("GET /api/mini/wallet-history", false, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		rows, e := store.shop.QueryContext(r.Context(), "SELECT id,delta,coalesce(note,''),created FROM ledger WHERE user_id=? ORDER BY id DESC LIMIT 100", id)
		if e != nil {
			http.Error(w, "history unavailable", 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var key, delta int64
			var note, at string
			if rows.Scan(&key, &delta, &note, &at) != nil {
				http.Error(w, "history unavailable", 503)
				return
			}
			out = append(out, map[string]any{"id": key, "delta_mmk": strconv.FormatInt(delta, 10), "at": at, "reason": note})
		}
		if rows.Err() != nil {
			http.Error(w, "history unavailable", 503)
			return
		}
		customerJSON(w, out)
	})
	register("GET /api/mini/payment-accounts", false, func(w http.ResponseWriter, r *http.Request, _ int64, _ string) {
		rows, e := store.shop.QueryContext(r.Context(), "SELECT id,name,account_number,instructions,coalesce(length(qr_png),0) FROM kbzpay_accounts WHERE active=1 ORDER BY id")
		if e != nil {
			http.Error(w, "accounts unavailable", 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, n int64
			var name, number, instructions string
			if rows.Scan(&id, &name, &number, &instructions, &n) != nil {
				http.Error(w, "accounts unavailable", 503)
				return
			}
			out = append(out, map[string]any{"id": id, "name": name, "number": number, "instructions": instructions, "has_qr": n > 0})
		}
		if rows.Err() != nil {
			http.Error(w, "accounts unavailable", 503)
			return
		}
		customerJSON(w, out)
	})
	register("GET /api/mini/payment-accounts/{id}/qr", false, func(w http.ResponseWriter, r *http.Request, _ int64, _ string) {
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var data []byte
		if e != nil || id < 1 || store.shop.QueryRowContext(r.Context(), "SELECT qr_png FROM kbzpay_accounts WHERE id=? AND active=1", id).Scan(&data) != nil || len(data) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
	})
	register("GET /api/mini/topups", false, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		rows, e := store.shop.QueryContext(r.Context(), "SELECT id,amount,status,created FROM topups WHERE user_id=? ORDER BY id DESC LIMIT 100", id)
		if e != nil {
			http.Error(w, "topups unavailable", 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var key, amount int64
			var status, at string
			if rows.Scan(&key, &amount, &status, &at) != nil {
				http.Error(w, "topups unavailable", 503)
				return
			}
			out = append(out, map[string]any{"id": key, "amount_mmk": strconv.FormatInt(amount, 10), "status": status, "at": at})
		}
		if rows.Err() != nil {
			http.Error(w, "topups unavailable", 503)
			return
		}
		customerJSON(w, out)
	})
	register("POST /api/mini/topups", true, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
		if r.ParseMultipartForm(3<<20) != nil {
			http.Error(w, "invalid upload", 400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		account, e1 := strconv.ParseInt(r.FormValue("account_id"), 10, 64)
		amount, e2 := strconv.ParseInt(r.FormValue("amount_mmk"), 10, 64)
		nonce := r.FormValue("idempotency_key")
		if e1 != nil || e2 != nil || account < 1 || amount < 1000 || amount > 1000000000 || !miniNonce.MatchString(nonce) {
			http.Error(w, "invalid top-up", 400)
			return
		}
		img, e := miniImage(r)
		if e != nil {
			http.Error(w, "invalid image", 400)
			return
		}
		sealed, e := sealFernet(store.security.key, img, clock())
		if e != nil {
			http.Error(w, "upload unavailable", 503)
			return
		}
		var topup int64
		e = financeTransaction(r.Context(), store.shop, func(c *sql.Conn) error {
			key := "go-mini-topup:" + strconv.FormatInt(id, 10) + ":" + nonce
			var oldAccount, oldAmount int64
			var proof string
			err := c.QueryRowContext(r.Context(), "SELECT id,payment_account_id,amount,proof_file FROM topups WHERE user_id=? AND checkout_token=?", id, key).Scan(&topup, &oldAccount, &oldAmount, &proof)
			if err == nil {
				previous, err := miniImageOpen(store.security.key, proof)
				if err != nil || oldAccount != account || oldAmount != amount || !bytes.Equal(previous, img) {
					return errConflict
				}
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			var name, number string
			if err = c.QueryRowContext(r.Context(), "SELECT name,account_number FROM kbzpay_accounts WHERE id=? AND active=1", account).Scan(&name, &number); err != nil {
				return err
			}
			row, err := c.ExecContext(r.Context(), "INSERT INTO topups(user_id,amount,proof_file,status,created,payment_account_id,payment_account_name,payment_account_number,checkout_token) VALUES(?,?,?,'pending',?,?,?,?,?)", id, amount, miniImagePrefix+sealed, clock().UTC().Format(time.RFC3339Nano), account, name, number, key)
			if err != nil {
				return err
			}
			topup, err = row.LastInsertId()
			return err
		})
		if e != nil {
			financialResponse(w, e)
			return
		}
		customerJSON(w, map[string]any{"id": topup, "status": "pending"})
	})
	register("GET /api/mini/support", false, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		rows, e := store.shop.QueryContext(r.Context(), "SELECT id,direction,kind,body,created_at,delivery,CASE WHEN telegram_file_id LIKE 'mini-image-v1:%' THEN 1 ELSE 0 END FROM support_messages WHERE customer_id=? AND (direction='incoming' OR delivery IN ('sent','unconfirmed')) ORDER BY id DESC LIMIT 100", id)
		if e != nil {
			http.Error(w, "support unavailable", 503)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var key int64
			var dir, kind, body, at, delivery string
			var attachment bool
			if rows.Scan(&key, &dir, &kind, &body, &at, &delivery, &attachment) != nil {
				http.Error(w, "support unavailable", 503)
				return
			}
			out = append(out, map[string]any{"id": key, "direction": dir, "kind": kind, "body": body, "at": at, "delivery": delivery, "attachment": attachment})
		}
		if rows.Err() != nil {
			http.Error(w, "support unavailable", 503)
			return
		}
		customerJSON(w, out)
	})
	register("GET /api/mini/support/{id}/image", false, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		key, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var stored string
		if e != nil || key < 1 || store.shop.QueryRowContext(r.Context(), "SELECT telegram_file_id FROM support_messages WHERE id=? AND customer_id=?", key, id).Scan(&stored) != nil || !strings.HasPrefix(stored, "mini-image-v1:") {
			http.NotFound(w, r)
			return
		}
		raw, e := miniImageOpen(store.security.key, miniImagePrefix+strings.TrimPrefix(stored, "mini-image-v1:"))
		if e != nil {
			http.Error(w, "image unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(raw)
	})
	register("POST /api/mini/support", true, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
		if r.ParseMultipartForm(3<<20) != nil {
			http.Error(w, "invalid message", 400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		body := strings.TrimSpace(r.FormValue("body"))
		nonce := r.FormValue("idempotency_key")
		if len(body) > 4000 || !miniNonce.MatchString(nonce) {
			http.Error(w, "invalid message", 400)
			return
		}
		var img []byte
		var file any
		kind := "text"
		if len(r.MultipartForm.File["image"]) > 0 {
			var e error
			img, e = miniImage(r)
			if e != nil {
				http.Error(w, "invalid image", 400)
				return
			}
			sealed, e := sealFernet(store.security.key, img, clock())
			if e != nil {
				http.Error(w, "upload unavailable", 503)
				return
			}
			file = "mini-image-v1:" + sealed
			kind = "photo"
		}
		if body == "" && len(img) == 0 {
			http.Error(w, "empty message", 400)
			return
		}
		var message int64
		e := financeTransaction(r.Context(), store.shop, func(c *sql.Conn) error {
			key := "mini-support:" + strconv.FormatInt(id, 10) + ":" + nonce
			var previous, oldKind string
			var oldFile sql.NullString
			err := c.QueryRowContext(r.Context(), "SELECT id,body,kind,telegram_file_id FROM support_messages WHERE reply_nonce=?", key).Scan(&message, &previous, &oldKind, &oldFile)
			if err == nil {
				if previous != body || oldKind != kind {
					return errConflict
				}
				if kind == "photo" {
					old, e := miniImageOpen(store.security.key, miniImagePrefix+strings.TrimPrefix(oldFile.String, "mini-image-v1:"))
					if e != nil || !bytes.Equal(old, img) {
						return errConflict
					}
				}
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			stamp := clock().UTC().Format(time.RFC3339Nano)
			if _, err = c.ExecContext(r.Context(), "INSERT INTO support_conversations(customer_id,created_at) VALUES(?,?) ON CONFLICT(customer_id) DO NOTHING", id, stamp); err != nil {
				return err
			}
			row, err := c.ExecContext(r.Context(), "INSERT INTO support_messages(customer_id,direction,kind,body,telegram_file_id,created_at,delivery,reply_nonce) VALUES(?,'incoming',?,?,?,?,'received',?)", id, kind, body, file, stamp, key)
			if err != nil {
				return err
			}
			message, err = row.LastInsertId()
			if err != nil {
				return err
			}
			_, err = c.ExecContext(r.Context(), "UPDATE support_conversations SET last_message_id=?,last_incoming_id=? WHERE customer_id=?", message, message, id)
			return err
		})
		if e != nil {
			financialResponse(w, e)
			return
		}
		customerJSON(w, map[string]any{"id": message, "delivery": "received"})
	})
	register("POST /api/mini/redeem", true, func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if r.ParseForm() != nil {
			http.Error(w, "invalid code", 400)
			return
		}
		if store.capacity == nil || provision == nil {
			http.Error(w, "redemption unavailable", 503)
			return
		}
		bot := goTelegramBot{shop: store.shop, admin: store.security, panels: store.capacity.panels, cache: store.capacity.cache, capacity: store.capacity, now: clock, quietRedeem: true}
		err := bot.redeemCode(r.Context(), id, r.PostForm.Get("code"), false, provision)
		var state string
		code := strings.ToUpper(strings.TrimSpace(r.PostForm.Get("code")))
		lookup := store.shop.QueryRowContext(r.Context(), "SELECT state FROM go_free_key_operations WHERE code=? AND customer_id=?", code, id).Scan(&state)
		if lookup == nil {
			switch state {
			case "completed", "unknown", "working", "reserved":
				customerJSON(w, map[string]string{"status": state})
				return
			case "failed":
				http.Error(w, "redemption failed; contact support", 409)
				return
			}
		}
		if err != nil {
			financialResponse(w, err)
			return
		}
		http.Error(w, "redemption status unavailable", 503)
	})
}
