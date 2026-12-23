package sipnet

import (
	"strings"
	"testing"
)

func TestProtectedClientHeaders(t *testing.T) {
	c := &Conn{}
	initial := NewRequest("REGISTER", "sip:ims.example.org")
	if string(c.requestBytes(initial)) != string(initial.Bytes()) {
		t.Fatal("initial REGISTER changed")
	}
	c.SetSecurityVerify("ipsec-3gpp;test=one,ipsec-3gpp;test=two")
	refresh := initial.Add("Security-Verify", "previous")
	if string(c.requestBytes(refresh)) != string(refresh.Bytes()) {
		t.Fatal("REGISTER changed")
	}
	for _, method := range []string{"INVITE", "SUBSCRIBE", "PRACK", "BYE", "UPDATE", "MESSAGE", "ACK", "CANCEL"} {
		req := NewRequest(method, "sip:test@example.org")
		original := string(req.Bytes())
		for range 2 {
			got := string(c.requestBytes(req))
			if strings.Count(got, "\r\nSecurity-Verify: ipsec-3gpp;test=one,ipsec-3gpp;test=two\r\n") != 1 {
				t.Fatalf("%s verify", method)
			}
			for _, h := range []string{"Require", "Proxy-Require"} {
				if strings.Contains(got, "\r\n"+h+": sec-agree\r\n") != (method != "ACK" && method != "CANCEL") {
					t.Fatalf("%s %s", method, h)
				}
			}
			if string(req.Bytes()) != original {
				t.Fatal("dialog modified")
			}
		}
	}
	existing := NewRequest("INVITE", "sip:test@example.org").Add("Require", "100rel, sec-agree").Add("Proxy-Require", "timer")
	wire := string(c.requestBytes(existing))
	if strings.Count(wire, "sec-agree") != 2 || !strings.Contains(wire, "100rel") || !strings.Contains(wire, "timer") {
		t.Fatal("other extensions lost")
	}
	if strings.Contains(string((&Conn{}).requestBytes(existing)), "Security-Verify") {
		t.Fatal("cross-connection data")
	}
}
