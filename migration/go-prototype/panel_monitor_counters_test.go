package main

import (
	"fmt"
	"testing"
	"time"
)

func TestMonitorCumulativeCounters(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, counters string
		valid          bool
	}{
		{"full-width", `{"rx_bytes":"18446744073709551615","tx_bytes":"0","scope":"interface"}`, true},
		{"aggregate", `{"rx_bytes":"10","tx_bytes":"20","scope":"all-non-loopback"}`, true},
		{"overflow", `{"rx_bytes":"18446744073709551616","tx_bytes":"0","scope":"interface"}`, false},
		{"noncanonical", `{"rx_bytes":"01","tx_bytes":"0","scope":"interface"}`, false},
		{"unknown scope", `{"rx_bytes":"1","tx_bytes":"0","scope":"unknown"}`, false},
		{"missing", `null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fmt.Sprintf(`{"sampled_at":%d,"network_totals":%s}`, now.Unix(), tc.counters)
			r := decodeMonitor([]byte(data), now)
			if r == nil || (r.Counters != nil) != tc.valid {
				t.Fatal("unexpected cumulative counter availability")
			}
		})
	}
}
