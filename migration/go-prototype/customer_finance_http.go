package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func telegramCustomer(raw, key string, now time.Time) (int64, error) {
	if key == "" || len(raw) == 0 || len(raw) > 8192 {
		return 0, errInvalid
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return 0, errInvalid
	}
	for name, value := range values {
		if name == "" || strings.ContainsAny(name, "\r\n=") || len(value) != 1 || strings.ContainsAny(value[0], "\r\n") {
			return 0, errInvalid
		}
	}
	provided, err := hex.DecodeString(values.Get("hash"))
	if err != nil || len(provided) != sha256.Size {
		return 0, errInvalid
	}
	values.Del("hash")
	components := make([]string, 0, len(values))
	for name, value := range values {
		components = append(components, name+"="+value[0])
	}
	sort.Strings(components)
	seed := hmac.New(sha256.New, []byte("WebAppData"))
	seed.Write([]byte(key))
	sig := hmac.New(sha256.New, seed.Sum(nil))
	sig.Write([]byte(strings.Join(components, "\n")))
	if !hmac.Equal(provided, sig.Sum(nil)) {
		return 0, errInvalid
	}
	stamp, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || stamp < now.Unix()-300 || stamp > now.Unix()+15 {
		return 0, errInvalid
	}
	var customer struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal([]byte(values.Get("user")), &customer) != nil || customer.ID <= 0 {
		return 0, errInvalid
	}
	return customer.ID, nil
}

func mountCustomerFinance(mux *http.ServeMux, store financeStore, botToken string, clock func() time.Time) {
	register := func(pattern string, handler func(http.ResponseWriter, *http.Request, int64)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			headers := r.Header.Values("X-Telegram-Init-Data")
			if len(headers) != 1 {
				http.Error(w, "Telegram authorization required", 401)
				return
			}
			id, err := telegramCustomer(headers[0], botToken, clock())
			if err != nil {
				http.Error(w, "Telegram authorization required", 401)
				return
			}
			handler(w, r, id)
		})
	}
	register("GET /api/customer/wallet", func(w http.ResponseWriter, r *http.Request, id int64) {
		amount, err := walletBalance(r.Context(), store.shop, id)
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]string{"balance_mmk": strconv.FormatInt(amount, 10)})
	})
	register("POST /api/customer/checkout", func(w http.ResponseWriter, r *http.Request, id int64) {
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		if err := r.ParseForm(); err != nil {
			financialResponse(w, errInvalid)
			return
		}
		plan, pErr := strconv.ParseInt(r.PostForm.Get("plan_id"), 10, 64)
		mmk, mErr := strconv.ParseInt(r.PostForm.Get("price_mmk"), 10, 64)
		if pErr != nil || mErr != nil {
			financialResponse(w, errInvalid)
			return
		}
		order, err := store.checkout(r.Context(), id, plan, mmk, r.PostForm.Get("idempotency_key"), clock())
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]string{"order_id": strconv.FormatInt(order, 10)})
	})
	register("GET /api/customer/orders/{id}", func(w http.ResponseWriter, r *http.Request, id int64) {
		order, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || order <= 0 {
			financialResponse(w, errInvalid)
			return
		}
		var name, status string
		var amount int64
		err = store.shop.QueryRowContext(r.Context(), `SELECT plan,status,amount FROM orders WHERE id=? AND user_id=?`, order, id).Scan(&name, &status, &amount)
		if err != nil {
			financialResponse(w, err)
			return
		}
		customerJSON(w, map[string]string{"plan": name, "status": status, "amount_mmk": strconv.FormatInt(amount, 10)})
	})
	register("GET /api/customer/keys/{kind}/{id}", func(w http.ResponseWriter, r *http.Request, id int64) {
		key, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || key <= 0 {
			financialResponse(w, errInvalid)
			return
		}
		query := `SELECT client_info FROM orders WHERE id=? AND user_id=? AND status='completed' AND deleted_at IS NULL AND client_info IS NOT NULL`
		switch r.PathValue("kind") {
		case "order":
		case "free":
			query = `SELECT client_info FROM free_keys WHERE id=? AND user_id=? AND deleted_at IS NULL AND client_info IS NOT NULL`
		default:
			financialResponse(w, errInvalid)
			return
		}
		var data string
		if err := store.shop.QueryRowContext(r.Context(), query, key, id).Scan(&data); err != nil {
			financialResponse(w, err)
			return
		}
		var result struct {
			Subscription string `json:"subscription_url"`
			Config       string `json:"uri"`
		}
		if json.Unmarshal([]byte(data), &result) != nil {
			http.Error(w, "key details unavailable", 503)
			return
		}
		customerJSON(w, result)
	})
}

func customerJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}
