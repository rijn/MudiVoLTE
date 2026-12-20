package main

// Numbers for outgoing calls from the phones: normalisation to E.164 and a
// destination policy (protection against calls to premium-rate and foreign
// destinations).

import (
	"errors"
	"strings"
)

// normalizeDialed brings a dialled number to E.164: "+44 7700…"/"0044…" →
// "+447700…"; a national number → "+<country>…" when default_country is set
// (nationalNumber: "07700…" in the UK, "912345678" in Chile, "8 912…" in
// Russia); short service numbers stay as they are.
func normalizeDialed(raw, defaultCountry string) (string, error) {
	s := strings.TrimSpace(raw)
	if i := strings.IndexAny(s, ";@"); i >= 0 {
		s = s[:i] // tail of a URI user part (;phone-context=…)
	}
	var out string
	switch {
	case strings.HasPrefix(s, "+"):
		out = "+" + digitsOnly(s[1:])
	case strings.HasPrefix(s, "00"):
		out = "+" + digitsOnly(s[2:])
	default:
		if n, ok := nationalNumber(digitsOnly(s), defaultCountry); ok {
			out = n
		} else {
			out = digitsOnly(s)
		}
	}
	d := strings.TrimPrefix(out, "+")
	if len(d) < 2 || len(d) > 15 {
		return "", errors.New("the number is too short or too long")
	}
	// The original string may hold only digits, + and separators.
	for _, r := range s {
		if !(r >= '0' && r <= '9') && !strings.ContainsRune("+-() .", r) {
			return "", errors.New("the number has characters that do not belong in one")
		}
	}
	return out, nil
}

// numberingPlan describes how a country writes its numbers inside the country:
// trunk is the prefix dialled before a national number ("0" in most of
// Europe, "8" in Russia, "1" in North America, "" where there is none) and
// lengths are the lengths of the national number without it. No lengths:
// any length.
type numberingPlan struct {
	trunk   string
	lengths []int
	keep    bool // the leading 0 is part of the number (Italy): never strip it
}

// numberingPlans lists the countries whose plan is not "trunk 0, any length".
// A country that is not listed uses that rule.
var numberingPlans = map[string]numberingPlan{
	"1":   {trunk: "1", lengths: []int{10}},                 // North America
	"7":   {trunk: "8", lengths: []int{10}},                 // Russia, Kazakhstan
	"375": {trunk: "8", lengths: []int{9}},                  // Belarus
	"30":  {lengths: []int{10}},                             // Greece
	"34":  {lengths: []int{9}},                              // Spain
	"39":  {keep: true, lengths: []int{6, 7, 8, 9, 10, 11}}, // Italy
	"45":  {lengths: []int{8}},                              // Denmark
	"47":  {lengths: []int{8}},                              // Norway
	"48":  {lengths: []int{9}},                              // Poland
	"56":  {lengths: []int{9}},                              // Chile
	"351": {lengths: []int{9}},                              // Portugal
	"352": {lengths: []int{6, 7, 8, 9, 10, 11}},             // Luxembourg
	"354": {lengths: []int{7}},                              // Iceland
	"356": {lengths: []int{8}},                              // Malta
	"357": {lengths: []int{8}},                              // Cyprus
	"371": {lengths: []int{8}},                              // Latvia
	"372": {lengths: []int{7, 8}},                           // Estonia
	"377": {lengths: []int{8, 9}},                           // Monaco
	"378": {keep: true, lengths: []int{6, 7, 8, 9, 10}},     // San Marino
	"420": {lengths: []int{9}},                              // Czechia
	"852": {lengths: []int{8}},                              // Hong Kong
	"853": {lengths: []int{8}},                              // Macau
	"65":  {lengths: []int{8}},                              // Singapore
	"965": {lengths: []int{8}},                              // Kuwait
	"968": {lengths: []int{8}},                              // Oman
	"973": {lengths: []int{8}},                              // Bahrain
	"974": {lengths: []int{8}},                              // Qatar
}

// nationalNumber turns the digits of a number written the national way into
// E.164 for the country code cc. ok is false when the digits do not look like
// a national number of that country: short service numbers (112, 1500) and
// numbers of unknown length stay as they are.
func nationalNumber(d, cc string) (string, bool) {
	if cc == "" || d == "" {
		return "", false
	}
	p, listed := numberingPlans[cc]
	if !listed {
		p = numberingPlan{trunk: "0"}
	}
	fits := func(n string) bool {
		if len(p.lengths) == 0 {
			return n != "" // trunk 0, any length: the rule before the table
		}
		for _, l := range p.lengths {
			if len(n) == l {
				return true
			}
		}
		return false
	}
	if p.trunk != "" && !p.keep && strings.HasPrefix(d, p.trunk) && fits(d[len(p.trunk):]) {
		return "+" + cc + d[len(p.trunk):], true
	}
	// Without a trunk prefix only a number of a known length is national:
	// anything else may be a service number.
	if (p.trunk == "" || p.keep || (p.trunk != "0" && !strings.HasPrefix(d, p.trunk))) && len(p.lengths) > 0 && fits(d) {
		return "+" + cc + d, true
	}
	return "", false
}

// dialAllowed reports whether an E.164 number starts with an allowed prefix.
// Short numbers (without "+") are allowed only when listed explicitly; "*"
// allows everything (the package default: the phones on the home network are
// our own).
func dialAllowed(allow []string, number string) bool {
	for _, p := range allow {
		if p == "*" {
			return true
		}
		if strings.HasPrefix(p, "+") {
			if strings.HasPrefix(number, "+") && strings.HasPrefix(number, p) {
				return true
			}
		} else if number == p {
			return true
		}
	}
	return false
}

// callerUser returns the user part for the From of an incoming call on the
// phone: the caller's number (with "+" if it had one) or anonymous.
func callerUser(from string) string {
	f := strings.TrimSpace(from)
	d := digitsOnly(f)
	switch {
	case d == "":
		return "anonymous"
	case strings.HasPrefix(f, "+"):
		return "+" + d
	case strings.HasPrefix(d, "0"):
		return d // national format: the phone calls back via default_country
	case len(d) >= 11:
		return "+" + d // international without "+"
	}
	return d
}
