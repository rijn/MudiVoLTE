package main

import (
	"strings"
	"testing"
)

// Spanish, German and French letters of the GSM alphabet go as GSM 7-bit
// (fork issue: ñ, é, ¿, ¡, ü were sent as UCS-2, 70 characters an SMS).
func TestSMSGSMLatin(t *testing.T) {
	for _, text := range []string{"¿Mañana?", "¡Hola!", "Grüße aus München", "Café à Genève", "£5 or ¥5 or $5 @ home §1", "Ærø Øst Åbo"} {
		if a, b := smsEncoding(text); a != "UTF-8" || string(b) != text {
			t.Errorf("smsEncoding(%q) = %s, want GSM (UTF-8 to smsd)", text, a)
		}
	}
	for _, text := range []string{"Olá", "¡Sí!", "Čačak", "Привет", "€5", "ΔΦ", "a`b", "¤"} { // Cyrillic on purpose
		if a, _ := smsEncoding(text); a != "UCS" {
			t.Errorf("smsEncoding(%q) = %s, want UCS", text, a)
		}
	}
	if got := smsParts(strings.Repeat("ñ", 160)); got != 1 {
		t.Errorf("160 × ñ = %d SMS, want 1", got)
	}
	if got := smsParts(strings.Repeat("ñ", 161)); got != 2 {
		t.Errorf("161 × ñ = %d SMS, want 2", got)
	}
}
