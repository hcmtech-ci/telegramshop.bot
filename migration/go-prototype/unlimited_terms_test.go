package main

import "testing"

func TestUnlimitedTermModes(t *testing.T) {
	const now int64 = 1700000000000
	before := renewalSnapshot{Quota: 1000, Expiry: now + dayMS, Up: 20, Down: 30}
	for _, tc := range []struct {
		m           unlimitedTerms
		quota, days int64
	}{
		{unlimitedTerms{}, 10 << 30, 30},
		{unlimitedTerms{UnlimitedData: true}, 0, 30},
		{unlimitedTerms{UnlimitedValidity: true}, 10 << 30, 0},
		{unlimitedTerms{true, true}, 0, 0},
	} {
		b, d, e := termValues("10", 30, tc.m)
		if e != nil || b != tc.quota || d != tc.days {
			t.Fatalf("terms %+v: %d %d %v", tc.m, b, d, e)
		}
		r, e := calculateRenewalTerms(before, b, d, now, "replace", "replace", tc.m)
		if e != nil || r.Quota != map[bool]int64{true: 0, false: before.Up + before.Down + b}[tc.m.UnlimitedData] || r.Expiry != map[bool]int64{true: 0, false: now + d*dayMS}[tc.m.UnlimitedValidity] {
			t.Fatalf("renewal %+v: %+v %v", tc.m, r, e)
		}
	}
	if _, _, e := termValues("0", 0, unlimitedTerms{}); e == nil {
		t.Fatal("finite zero accepted")
	}
	if _, e := calculateRenewalTerms(before, 0, 0, now, "invalid", "keep", unlimitedTerms{UnlimitedData: true}); e == nil {
		t.Fatal("invalid policy accepted")
	}
	unlimited := renewalSnapshot{Quota: 0, Expiry: 0, Up: 20, Down: 30}
	r, e := calculateRenewalTerms(unlimited, 10<<30, 30, now, "add", "add", unlimitedTerms{})
	if e != nil || r.Quota != 0 || r.Expiry != 0 {
		t.Fatal(r, e)
	}
}
