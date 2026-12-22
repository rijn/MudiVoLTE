package auth

import (
	"strings"
	"testing"
)

// The Security-Server of a P-CSCF of Telefonica Germany (issue #1): the
// mechanism it prefers names no SPIs and ports; the other one does.
func TestChooseSkipsMechanismWithoutSPIs(t *testing.T) {
	ms, err := ParseMechanisms("ipsec-3gpp;q=0.7;alg=hmac-md5-96;mod=trans;spi-c=39760832;spi-s=50290649;port-c=6054;port-s=6060,ipsec-3gpp;q=0.8;alg=hmac-sha-1-96;mod=trans")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Choose(ms)
	if err != nil {
		t.Fatal(err)
	}
	if m.Alg != "hmac-md5-96" || m.SPIc != 39760832 || m.SPIs != 50290649 || m.PortC != 6054 || m.PortS != 6060 {
		t.Fatalf("chose %+v", m)
	}
	if v := VerifyHeader(ms); !strings.Contains(v, "q=0.8;alg=hmac-sha-1-96;mod=trans") {
		t.Fatalf("Security-Verify must echo every mechanism: %s", v)
	}
	only, _ := ParseMechanisms("ipsec-3gpp;q=0.8;alg=hmac-sha-1-96;mod=trans")
	if _, err := Choose(only); err == nil || !strings.Contains(err.Error(), "Security-Server: ipsec-3gpp;q=0.8") {
		t.Fatalf("no complete mechanism: %v", err)
	}
}
