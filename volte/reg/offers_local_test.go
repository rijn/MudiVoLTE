package reg

import (
	"testing"

	"github.com/xarvel/MudiVoLTE/volte/auth"
)

func TestChooseOfferedLocal(t *testing.T) {
	n := auth.Mechanism{Name: auth.MechIPsec3GPP, Alg: "hmac-sha-1-96", Ealg: "null", Prot: "esp", Mode: "trans", SPIc: 1, SPIs: 2, PortC: 3, PortS: 4, Q: 1}
	a := n
	a.Ealg = "aes-cbc"
	a.Q = 0.5
	strict := []Offer{{a.Alg, a.Ealg}}
	if _, err := chooseOffered([]auth.Mechanism{n}, strict); err == nil {
		t.Fatal("accepted an unoffered null response")
	}
	in := []auth.Mechanism{n, a}
	if got, err := chooseOffered(in, strict); err != nil || got.Ealg != a.Ealg || in[0].Ealg != n.Ealg {
		t.Fatal("failed to keep the negotiated mode and the original server list separate")
	}
	if got, err := chooseOffered(in, append(strict, Offer{n.Alg, n.Ealg})); err != nil || got.Ealg != n.Ealg {
		t.Fatal("did not follow preference among common offers")
	}
	n.Ealg = ""
	if _, err := chooseOffered([]auth.Mechanism{n}, strict); err == nil {
		t.Fatal("accepted a response without encryption")
	}
}
