package reg

import (
	"testing"
	"time"

	"github.com/emiago/sipgo/sip"
)

// An IPv6 reference has many spellings: upper or lower case hex, with or
// without "::" and leading zeros. The network may write our contact back in
// another one (RFC 5954 §4.1 compares them in binary); IPv4 has only one.
const ourHostPort = "[2001:db8::7]:6100" // as netip.AddrPortFrom(...).String() writes it

var spellings = []string{
	"[2001:db8::7]:6100",
	"[2001:DB8::7]:6100",
	"[2001:db8:0:0:0:0:0:7]:6100",
	"[2001:0db8:0000:0000:0000:0000:0000:0007]:6100",
}

// The network ends our registration or shortens it (reg-event, RFC 3680;
// network-initiated re-authentication, TS 24.229 §5.1.1.5A): the client
// sees it whatever the spelling of our address.
func TestReginfoIPv6ContactSpellings(t *testing.T) {
	for _, hp := range spellings {
		body := []byte(`<reginfo xmlns="urn:ietf:params:xml:ns:reginfo" version="1" state="full">` +
			`<registration aor="sip:001010000000001@ims.test" id="r1" state="terminated">` +
			`<contact id="c1" state="terminated" event="deactivated"><uri>sip:001010000000001@` + hp +
			`;transport=tcp</uri></contact></registration></reginfo>`)
		n, err := readReginfo(body, ourHostPort)
		if err != nil || n.ended != "contact deactivated" {
			t.Errorf("our contact as %s, terminated: ended %q, %v", hp, n.ended, err)
		}
		body = []byte(`<reginfo xmlns="urn:ietf:params:xml:ns:reginfo" version="2" state="full">` +
			`<registration aor="sip:001010000000001@ims.test" id="r1" state="active">` +
			`<contact id="c1" state="active" event="shortened" expires="600"><uri>sip:001010000000001@` + hp +
			`;transport=tcp</uri></contact></registration></reginfo>`)
		n, err = readReginfo(body, ourHostPort)
		if err != nil || !n.shortened || n.expires != 600*time.Second {
			t.Errorf("our contact as %s, shortened: %+v, %v", hp, n, err)
		}
	}
	// Another port on the same address is not ours.
	body := []byte(`<reginfo xmlns="urn:ietf:params:xml:ns:reginfo" version="1" state="full">` +
		`<registration aor="sip:001010000000001@ims.test" id="r1" state="active">` +
		`<contact id="c1" state="terminated" event="deactivated"><uri>sip:001010000000001@[2001:db8::7]:6101</uri></contact>` +
		`</registration></reginfo>`)
	if n, _ := readReginfo(body, ourHostPort); n.ended != "" {
		t.Errorf("another contact's end taken for ours: %q", n.ended)
	}
}

// The registrar grants less than asked in the expires of our Contact
// (RFC 3261 §10.3 step 8): the refresh comes before that.
func TestGrantedIPv6ContactSpellings(t *testing.T) {
	const asked = 600000 * time.Second
	for _, hp := range append(spellings, "10.0.0.2:6100") {
		want := ourHostPort
		if hp[0] != '[' {
			want = hp
		}
		raw := "SIP/2.0 200 OK\r\nVia: SIP/2.0/TCP " + want + ";branch=z9hG4bK1\r\nCSeq: 2 REGISTER\r\n" +
			"Contact: <sip:001010000000001@" + hp + ";transport=tcp>;expires=3600\r\nContent-Length: 0\r\n\r\n"
		msg, err := sip.ParseMessage([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		got, err := granted(msg.(*sip.Response), want, asked)
		if err != nil || got != time.Hour {
			t.Errorf("our contact as %s with expires=3600: granted %v, %v; want 1h", hp, got, err)
		}
	}
}

func TestRandPortBelowEphemeral(t *testing.T) {
	for i := 0; i < 2000; i++ {
		if p := randPort(); p < 20000 || p >= 32768 {
			t.Fatalf("port %d", p)
		}
	}
}
