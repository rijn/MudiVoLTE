package main

import "testing"

// National numbers without the trunk 0 of Europe (fork issue: Chile dials
// 912345678), with another trunk prefix (Russia 8, North America 1) and with
// a 0 that belongs to the number (Italy).
func TestNormalizeNationalPlans(t *testing.T) {
	cases := []struct{ in, cc, want string }{
		{"912345678", "56", "+56912345678"},
		{"9 1234 5678", "56", "+56912345678"},
		{"221234567", "56", "+56221234567"},
		{"133", "56", "133"},   // Chilean emergency/service number stays short
		{"1500", "56", "1500"}, // service number
		{"+56912345678", "56", "+56912345678"},
		{"0912345678", "56", "0912345678"}, // Chile has no trunk 0: unknown form stays
		{"89123456789", "7", "+79123456789"},
		{"9123456789", "7", "+79123456789"},
		{"0612345678", "39", "+390612345678"}, // Italy keeps its 0
		{"3123456789", "39", "+393123456789"},
		{"2025550123", "1", "+12025550123"},
		{"12025550123", "1", "+12025550123"},
		{"611", "1", "611"},
		{"612345678", "34", "+34612345678"},
		{"99123456", "357", "+35799123456"},
		{"01701234567", "49", "+491701234567"}, // trunk 0 as before
		{"017", "49", "+4917"},                 // the old rule for any length
		{"912345678", "", "912345678"},         // no country: as dialled
		{"0044 7700 900456", "56", "+447700900456"},
	}
	for _, c := range cases {
		got, err := normalizeDialed(c.in, c.cc)
		if err != nil || got != c.want {
			t.Errorf("normalizeDialed(%q, %q) = %q, %v; want %q", c.in, c.cc, got, err, c.want)
		}
	}
}

// A caller ID in the national format matches an allow entry in E.164: the
// network may present the caller either way.
func TestNumberAllowedNationalCaller(t *testing.T) {
	allow := []string{"+56912345678", "+491701234567"}
	for from, want := range map[string]bool{
		"912345678":     true,
		"+56912345678":  true,
		"01701234567":   true,
		"1701234567":    true,
		"+491701234567": true,
		"912345679":     false,
		"2345678":       false, // a tail of an entry, but more than a country code missing
		"345678":        false, // too short to match by suffix
		"+12345678":     false, // international and not a suffix: no reverse match
	} {
		if got := numberAllowed(allow, from); got != want {
			t.Errorf("numberAllowed(%q) = %v, want %v", from, got, want)
		}
	}
}
