package call

import (
	"net/netip"
	"testing"
	"time"

	"github.com/emiago/sipgo/sip"
)

// The INVITE says the UE takes early media (RFC 5009); a 183 with SDP and
// P-Early-Media sendrecv is early media for the caller (an operator's
// announcement such as "the number is not available"), a 183 with SDP
// without it is only ringing (the phone plays its own ringback).
func TestOutboundEarlyMedia(t *testing.T) {
	for _, tc := range []struct {
		name string
		pem  string
		want State
	}{
		{"authorized", "sendrecv", StateEarly},
		{"sendonly", "sendonly", StateEarly},
		{"inactive", "inactive", StateRinging},
		{"no header", "", StateRinging},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newNet(t)
			if _, err := n.m.Dial("+447700900002", netip.MustParseAddrPort("127.0.0.1:41000")); err != nil {
				t.Fatal(err)
			}
			inv := n.recv(sip.INVITE)
			if got := headerValue(inv.req, "P-Early-Media"); got != "supported" {
				t.Errorf("INVITE P-Early-Media = %q, want supported", got)
			}
			hdrs := map[string]string{"Contact": "<sip:127.0.0.1:9900>"}
			if tc.pem != "" {
				hdrs["P-Early-Media"] = tc.pem
			}
			respond(inv, 183, "Session Progress", "callee", hdrs, answerSDP)
			for {
				select {
				case s := <-n.states:
					if s == StateEarly || s == StateRinging {
						if s != tc.want {
							t.Fatalf("state %v, want %v", s, tc.want)
						}
						return
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("no state after the 183, want %v", tc.want)
				}
			}
		})
	}
}

func TestEarlyMediaAuthorized(t *testing.T) {
	for v, want := range map[string]bool{
		"sendrecv": true, "SENDONLY": true, "inactive, sendrecv": true,
		"inactive": false, "recvonly": false, "gated": false, "supported": false, "": false,
	} {
		if EarlyMediaAuthorized(v) != want {
			t.Errorf("%q: want %v", v, want)
		}
	}
}
