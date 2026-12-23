package sipnet

import (
	"strings"
	"testing"

	"github.com/emiago/sipgo/sip"
)

// The Via of an INVITE from the P-CSCF of Telefonica Germany (issue #1,
// addresses replaced) comes back in a response as it was sent.
func TestResponseKeepsViaWithQuotedParameter(t *testing.T) {
	first := `SIP/2.0/TCP [2001:db8:0:1::2]:6060;oc-algo="loss";oc;branch=z9hG4bKmavodi-0-264-a79-9-6402`
	for _, vias := range [][]string{
		{first},
		{first + `, SIP/2.0/UDP [2001:db8::9];x="a b";branch=z9hG4bKb`, `SIP/2.0/TCP 192.0.2.7:5060;branch=z9hG4bKc;received=192.0.2.7`},
		{`SIP/2.0/TCP 192.0.2.1:9900;branch=z9hG4bKplain;Role=3;Hpt=90b2_36`},
	} {
		frame := "INVITE sip:u@h SIP/2.0\r\n"
		for _, v := range vias {
			frame += "Via: " + v + "\r\n"
		}
		frame += "From: <sip:a@b>;tag=1\r\nTo: <sip:c@d>\r\nCall-ID: x\r\nCSeq: 1 INVITE\r\nContent-Length: 0\r\n\r\n"
		m, err := sip.ParseMessage([]byte(frame))
		if err != nil {
			t.Fatal(err)
		}
		req := m.(*sip.Request)
		repairVia(req, []byte(frame))
		var want []string
		for _, v := range vias {
			for _, hop := range splitOutsideQuotes(v, ',') {
				want = append(want, strings.TrimSpace(hop))
			}
		}
		res := sip.NewResponseFromRequest(req, 200, "OK", nil)
		got := res.GetHeaders("Via")
		if len(got) != len(want) {
			t.Fatalf("%d Via hops, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i].Value() != want[i] {
				t.Errorf("hop %d:\n got %s\nwant %s", i, got[i].Value(), want[i])
			}
		}
		if b, _ := req.Via().Params.Get("branch"); !strings.HasPrefix(b, "z9hG4bK") || strings.ContainsAny(b, `=;"`) {
			t.Errorf("branch %q", b)
		}
	}
}
