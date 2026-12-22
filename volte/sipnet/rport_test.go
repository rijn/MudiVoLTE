package sipnet

import (
	"bufio"
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emiago/sipgo/sip"
)

// A request whose Via asks for rport gets a response whose Via names the
// address and port it came from (RFC 3581 §4), over IPv6 too: the P-CSCF of
// an IPv6-only operator sends rport, and a Via of ";rport;received" was
// dropped (issue #1).
func TestResponseViaRport(t *testing.T) {
	for _, local := range []string{"[::1]:0", "127.0.0.1:0"} {
		t.Run(local, func(t *testing.T) {
			ln, err := Listen(netip.MustParseAddrPort(local), func(c *Conn, req *sip.Request) {
				_ = c.Respond(req, 200, "OK")
			}, discard())
			if err != nil {
				t.Skip("no loopback for", local, err)
			}
			defer ln.Close()
			d := net.Dialer{Timeout: 2 * time.Second}
			nc, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer nc.Close()
			from := netip.MustParseAddrPort(nc.LocalAddr().String())
			via := "SIP/2.0/TCP " + netip.AddrPortFrom(from.Addr(), 6058).String() + ";branch=z9hG4bKrport;rport"
			req := "OPTIONS sip:ue@" + ln.Addr().String() + " SIP/2.0\r\nVia: " + via + "\r\nFrom: <sip:p@x>;tag=1\r\nTo: <sip:ue@y>\r\nCall-ID: rport-test\r\nCSeq: 1 OPTIONS\r\nContent-Length: 0\r\n\r\n"
			if _, err := nc.Write([]byte(req)); err != nil {
				t.Fatal(err)
			}
			_ = nc.SetReadDeadline(time.Now().Add(3 * time.Second))
			r := bufio.NewReader(nc)
			var got string
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					t.Fatalf("no response: %v", err)
				}
				if strings.HasPrefix(line, "Via:") || strings.HasPrefix(line, "v:") {
					got = strings.TrimSpace(line)
				}
				if line == "\r\n" {
					break
				}
			}
			want := ";rport=" + strconv.Itoa(int(from.Port())) + ";received=" + from.Addr().String()
			if !strings.HasSuffix(got, want) {
				t.Fatalf("Via %q, want it to end with %q", got, want)
			}
		})
	}
}
