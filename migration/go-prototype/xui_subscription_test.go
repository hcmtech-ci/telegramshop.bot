package main

import (
	"fmt"
	"testing"
)

func TestXUISubscriptionBaseValidation(t *testing.T) {
	for _, tc := range []struct {
		base, id string
		want     bool
	}{
		{"https://sub.example.test/custom/", "abc123", true},
		{"http://sub.example.test/custom/", "abc123", false},
		{"https://sub.example.test/custom", "abc123", false},
		{"https://user:pass@sub.example.test/custom/", "abc123", false},
		{"https://sub.example.test/custom/?x=1", "abc123", false},
		{"https://sub.example.test/custom/../", "abc123", false},
		{"https://sub.example.test/custom/", "../other", false},
	} {
		t.Setenv("HCM_XUI_SUBSCRIPTION_BASES", fmt.Sprintf(`{"7":%q}`, tc.base))
		if got := xuiSubscriptionURL(7, tc.id); (got != "") != tc.want {
			t.Fatalf("unexpected validation for %q", tc.base)
		}
		if xuiSubscriptionURL(8, tc.id) != "" {
			t.Fatal("cross-panel base accepted")
		}
	}
}
