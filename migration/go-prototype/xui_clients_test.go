package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestV3ClientReadEditDeletePreservesIdentityAndTraffic(t *testing.T) {
	const email = "U-Kyaw-41-fixturehash"
	const uuid = "e8c06d4b-951c-46c5-b224-c4a86e45e21f"
	const subID = "fixture-subscription"
	var quota, expiry, devices int64 = 10 << 30, 2000000000000, 2
	enabled, exists := true, true
	trafficUp, trafficDown := int64(111), int64(222)
	var deleteQuery string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-client-token" {
			http.Error(w, "redacted", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/panel/api/inbounds/get/13":
			fmt.Fprint(w, `{"success":true,"obj":{"id":13,"protocol":"vless","nodeId":0,"enable":true}}`)
		case "/panel/api/clients/get/" + email:
			if !exists {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"success":true,"obj":{"client":{"uuid":%q,"email":%q,"subId":%q,"totalGB":%d,"expiryTime":%d,"limitIp":%d,"enable":%t,"flow":"xtls-rprx-vision"},"inboundIds":[13]}}`, uuid, email, subID, quota, expiry, devices, enabled)
		case "/panel/api/clients/traffic/" + email:
			fmt.Fprintf(w, `{"success":true,"obj":{"email":%q,"up":%d,"down":%d}}`, email, trafficUp, trafficDown)
		case "/panel/api/clients/update/" + email:
			var request struct {
				Client   map[string]json.RawMessage `json:"client"`
				Inbounds []int64                    `json:"inboundIds"`
			}
			if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Inbounds) != 1 || request.Inbounds[0] != 13 {
				http.Error(w, "invalid update", http.StatusBadRequest)
				return
			}
			var gotUUID, gotEmail, gotSub string
			var gotQuota, gotExpiry, gotDevices int64
			var gotEnabled bool
			_ = json.Unmarshal(request.Client["uuid"], &gotUUID)
			_ = json.Unmarshal(request.Client["email"], &gotEmail)
			_ = json.Unmarshal(request.Client["subId"], &gotSub)
			_ = json.Unmarshal(request.Client["totalGB"], &gotQuota)
			_ = json.Unmarshal(request.Client["expiryTime"], &gotExpiry)
			_ = json.Unmarshal(request.Client["limitIp"], &gotDevices)
			_ = json.Unmarshal(request.Client["enable"], &gotEnabled)
			if gotUUID != uuid || gotEmail != email || gotSub != subID || gotQuota != 20<<30 || gotExpiry != 2100000000000 || gotDevices != 3 || !gotEnabled || request.Client["up"] != nil || request.Client["down"] != nil {
				http.Error(w, "identity, traffic or limits changed incorrectly", http.StatusConflict)
				return
			}
			quota, expiry, devices, enabled = gotQuota, gotExpiry, gotDevices, gotEnabled
			// Simulate the panel applying an update while the response is lost.
			w.WriteHeader(http.StatusGatewayTimeout)
		case "/panel/api/clients/del/" + email:
			deleteQuery = r.URL.RawQuery
			exists = false
			fmt.Fprint(w, `{"success":true,"obj":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := xuiWithTransport(panelAccess{URL: server.URL, Mode: "bearer", Token: "fixture-client-token"}, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	before, err := client.readClient(context.Background(), email)
	if err != nil || before.ID != uuid || before.SubID != subID || before.Protocol != "vless" || before.Up != 111 || before.Down != 222 {
		t.Fatal("client detail did not preserve identity or traffic", before, err)
	}
	if before.revision(7) == "" {
		t.Fatal("client revision missing")
	}
	if err := client.updateClient(context.Background(), before, 13, 20<<30, 2100000000000, 3, true); err != nil {
		t.Fatal("lost response was not reconciled by verified readback", err)
	}
	after, err := client.readClient(context.Background(), email)
	if err != nil || after.ID != uuid || after.SubID != subID || after.Up != before.Up || after.Down != before.Down || after.Quota != 20<<30 || after.DeviceLimit != 3 {
		t.Fatal("edit changed identity or traffic counters", after, err)
	}
	if err := client.deleteClient(context.Background(), after, 13); err != nil {
		t.Fatal("delete did not verify missing remote client", err)
	}
	if deleteQuery != "keepTraffic=1" {
		t.Fatal("delete did not preserve historical traffic", deleteQuery)
	}
	if _, err := client.readClient(context.Background(), email); err == nil {
		t.Fatal("deleted client remained readable")
	}
}
