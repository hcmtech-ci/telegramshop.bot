package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAutomationTelegramHistoryIsCustomerScoped(t *testing.T) {
	shop, _ := automationV18Fixture(t)
	ctx := context.Background()
	if err := migrateUnlimitedTerms(ctx, shop); err != nil {
		t.Fatal(err)
	}
	if _, err := shop.Exec(`INSERT INTO users(id,name,balance,created) VALUES(42,'Second Synthetic Customer',0,?)`, automationNow(time.Now())); err != nil {
		t.Fatal(err)
	}
	var plan, price int64
	if err := shop.QueryRow(`SELECT id,price_mmk FROM group_plans WHERE active=1 ORDER BY id LIMIT 1`).Scan(&plan, &price); err != nil {
		t.Fatal(err)
	}
	mandate := insertLegacyPurchaseMandate(t, shop, 41, "legacy-history-customer-41", plan, time.Now())
	for _, item := range []struct {
		id, operation   string
		customer, order int64
	}{
		{"auto-history-customer-41", "checkout:41:private-order-41001", 41, 41001},
		{"auto-history-customer-42", "checkout:42:private-order-42002", 42, 42002},
	} {
		mandateID := mandate
		if item.customer == 42 {
			mandateID = insertLegacyPurchaseMandate(t, shop, 42, "legacy-history-customer-42", plan, time.Now())
		}
		if _, err := shop.Exec(`INSERT INTO go_automation_executions(id,mandate_id,mandate_revision,customer_id,kind,operation_id,state,amount_mmk,snapshot_json,order_id,claimed_at,completed_at,attempt_count)
			VALUES(?,?,1,?,'purchase',?,'completed',?,'{}',?,?,?,1)`, item.id, mandateID, item.customer, item.operation, price, item.order, automationNow(time.Now()), automationNow(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		body = payload.Text
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()
	api := newTelegramAPI("SYNTHETIC_TOKEN")
	api.base = server.URL
	bot := goTelegramBot{shop: shop, api: api}
	if err := bot.showCustomerAutomationHistory(ctx, 41, 41); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "41001") || strings.Contains(body, "42002") {
		t.Fatal("automation history leaked another customer's operation", body)
	}
}

func intText(value int64) string { return strconv.FormatInt(value, 10) }
