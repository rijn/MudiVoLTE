package main

import (
	"strings"
	"testing"
)

// On a 5G standalone cell QENG has no LTE entry: the line used to stop with
// "no LTE entry". The reply below is the example of the RG650V AT manual.
func TestQENGStandalone(t *testing.T) {
	out := "+QENG: \"servingcell\",\"NOCONN\",\"NR5G-SA\",\"TDD\",460,01,9013B004,299,690E0F,633984,78,12,-107,-13,2,1,-\r\n\r\nOK"
	got, err := parseQENGANI(out)
	want := "3GPP-NR-TDD;utran-cell-id-3gpp=46001690E0F09013B004"
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	if _, err := parseQENGANI("+QENG: \"servingcell\",\"NOCONN\",\"NR5G-SA\",\"TDD\",460\r\nOK"); err == nil {
		t.Error("a short SA entry accepted")
	}
	if _, err := parseQENGANI("+QENG: \"servingcell\",\"SEARCH\"\r\nOK"); err == nil || !strings.Contains(err.Error(), "NR5G-SA") {
		t.Errorf("no cell: %v", err)
	}
}

// A one-digit MNC gets its leading 0 in the cell ID.
func TestQENGShortMNC(t *testing.T) {
	out := "+QENG: \"servingcell\",\"NOCONN\",\"LTE\",\"FDD\",730,1,1A2B3C4,123,1300,3,5,5,1F4,-90,-10,-60,10,-\r\nOK"
	got, err := parseQENGANI(out)
	if err != nil || !strings.HasPrefix(got, "3GPP-E-UTRAN-FDD;utran-cell-id-3gpp=73001") {
		t.Fatalf("got %q, %v", got, err)
	}
}
