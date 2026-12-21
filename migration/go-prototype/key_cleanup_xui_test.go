package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestUpstreamCleanupFailsClosed(t *testing.T) {
	for version, want := range map[string]cleanupCapability{"v2.8.11": cleanupManualReview, "v3.12.0": cleanupReadOnly, "v3.12.1": cleanupUnsupported, "": cleanupUnsupported} {
		if got := upstreamCleanupCapability(version); got != want {
			t.Fatal(version, got)
		}
	}
	key := managedCleanupKey{Panel: 7, Inbound: 13, ClientID: "original-uuid", Email: "fixture-client", Subscription: "fixture-sub"}
	var calls, writes, scenario atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet {
			writes.Add(1)
			http.Error(w, "unexpected mutation", 500)
			return
		}
		switch r.URL.Path {
		case "/panel/api/clients/get/fixture-client":
			switch scenario.Load() {
			case 0:
				http.NotFound(w, r)
				return
			case 1:
				fmt.Fprint(w, `{"success":true,"obj":{"client":{"uuid":"replacement-uuid","email":"fixture-client","subId":"fixture-sub","totalGB":0,"expiryTime":2000000000000,"limitIp":1,"enable":false},"inboundIds":[13]}}`)
			default:
				fmt.Fprint(w, `{"success":true,"obj":{"client":{"uuid":"original-uuid","email":"fixture-client","subId":"fixture-sub","totalGB":0,"expiryTime":2000000000000,"limitIp":1,"enable":false},"inboundIds":[13]}}`)
			}
		case "/panel/api/clients/traffic/fixture-client":
			fmt.Fprint(w, `{"success":true,"obj":{"email":"fixture-client","up":0,"down":0}}`)
		case "/panel/api/inbounds/get/13":
			fmt.Fprint(w, `{"success":true,"obj":{"id":13,"protocol":"vless","nodeId":0,"enable":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := xuiWithTransport(panelAccess{URL: server.URL, Mode: "bearer", Token: "fixture-token"}, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	reader := xuiCleanupReader{version: "v3.12.0", panel: 7, client: client, now: time.Now}
	worker := cleanupWorker{remote: reader}
	if err := worker.start(context.Background(), key); !errors.Is(err, errUnsafeCleanupAdapter) || calls.Load() != 0 {
		t.Fatal("unsafe adapter reached remote or durable claim", err, calls.Load())
	}
	if probe, err := reader.Probe(context.Background(), key); probe.Absent || !errors.Is(err, errCleanupEvidenceIncomplete) {
		t.Fatal("email 404 was treated as authoritative absence", probe.Absent, err)
	}
	scenario.Store(1)
	if probe, err := reader.Probe(context.Background(), key); probe.Absent || !errors.Is(err, errConflict) {
		t.Fatal("replacement identity accepted", probe.Absent, err)
	}
	scenario.Store(2)
	if probe, err := reader.Probe(context.Background(), key); err != nil || probe.Absent || probe.Observation.ExpiryMS != 2000000000000 {
		t.Fatal("remote expiry not retained", err)
	}
	if err := reader.DeleteIfUnchanged(context.Background(), key, cleanupObservation{}); !errors.Is(err, errUnsafeCleanupAdapter) || writes.Load() != 0 {
		t.Fatal("read-only adapter attempted deletion", err, writes.Load())
	}
}
