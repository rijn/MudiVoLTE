package reg

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/xarvel/MudiVoLTE/volte/ipsec"
)

// The Via of every request carries the UE's host:port as the network has to
// read it back: an IPv6 address in brackets (RFC 3261 §25.1, RFC 5954).
func TestSubscribeViaOverIPv6(t *testing.T) {
	for _, tc := range []struct{ ue, want string }{
		{"10.0.0.7", "SIP/2.0/TCP 10.0.0.7:6100;"},
		{"2001:db8::7", "SIP/2.0/TCP [2001:db8::7]:6100;"},
	} {
		c := &Client{cfg: Config{IMPU: "sip:001010000000001@ims.test", UEAddr: netip.MustParseAddr(tc.ue)}}
		s := &session{sa: ipsec.Set{UE: ipsec.Endpoint{Addr: netip.MustParseAddr(tc.ue), PortS: 6100}}}
		sub := &subscription{callID: "x", localTag: "t", target: "<sip:001010000000001@ims.test>"}
		via := c.subscribeRequest(s, sub, 0, 1).Get("Via")
		if !strings.HasPrefix(via, tc.want) {
			t.Errorf("UE %s: Via %q, want it to start with %q", tc.ue, via, tc.want)
		}
	}
}
