package main

import (
	"context"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xarvel/MudiVoLTE/volte/reg"
)

// voice=builtin turns the modem's SMS over IMS off before the session
// stands: with it on, the tested network refused every outgoing SMS with +CMS ERROR: 350;
// off, they went over SGs at once (live test 2026-12-20). ims_sms=1 keeps it.
func TestBuiltinSetsSMSOverIMS(t *testing.T) {
	for _, tc := range []struct {
		imsSMS bool
		want   string
	}{{false, "AT+CASIMS=0"}, {true, "AT+CASIMS=1"}} {
		var cmds []string
		m := fakeModem(map[string]string{
			`AT+QCFG="ims"`: "+QCFG: \"ims\",1,1\r\nOK",
			"AT+CFUN?":      "+CFUN: 1\r\nOK",
		}, &cmds)
		s := &service{cfg: defaultConfig(), log: quietLog(), link: m.link, modem: m,
			state: newStateWriter(filepath.Join(t.TempDir(), "state.json"), quietLog()), net: &netSwitch{}}
		s.cfg.IMSSMS = tc.imsSMS
		s.prepareVoice = func() error { return nil }
		line, _, _, _ := newTestLine(t, 16000)
		ctx, cancel := context.WithCancel(context.Background())
		s.sleep = func(c context.Context, d time.Duration) error { cancel(); return c.Err() }
		tr := newRegTracker()
		_, _ = s.builtinUp(line)(ctx, tr)
		if !slices.Contains(cmds, tc.want) {
			t.Errorf("ims_sms=%v: %s not sent: %v", tc.imsSMS, tc.want, cmds)
		}
	}
}

func TestIPsecOffers(t *testing.T) {
	c := &Config{}
	if o, err := c.ipsecOffers(); err != nil || o != nil {
		t.Fatalf("default: %v %v (the library offers hmac-md5-96/null then)", o, err)
	}
	c.IPsecOffers = []string{"hmac-sha-1-96/aes-cbc", " hmac-md5-96 / null ", "hmac-sha-1-96"}
	o, err := c.ipsecOffers()
	want := []reg.Offer{{Alg: "hmac-sha-1-96", Ealg: "aes-cbc"}, {Alg: "hmac-md5-96", Ealg: "null"}, {Alg: "hmac-sha-1-96", Ealg: "null"}}
	if err != nil || !slices.Equal(o, want) {
		t.Fatalf("got %v %v, want %v", o, err, want)
	}
	for _, bad := range []string{"sha256/null", "hmac-md5-96/aes-gcm", ""} {
		c.IPsecOffers = []string{bad}
		if _, err := c.ipsecOffers(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// A bad value does not stop the registration: the default pair is offered.
	c.IPsecOffers = []string{"sha256/null"}
	rc := regConfigForTest(t, c)
	if rc.Offers != nil {
		t.Errorf("bad ipsec_offers reached the registration: %v", rc.Offers)
	}
}

// The IMS profile is found by ims_apn; an operator whose IMS APN has
// another name ("IMS-APN", "ims.operator") needs no profile number.
func TestIMSProfileByAPN(t *testing.T) {
	out := "+CGDCONT: 1,\"IPV4V6\",\"internet\"\r\n+CGDCONT: 3,\"IPV4V6\",\"ims.entel\"\r\nOK"
	for _, tc := range []struct {
		cfg  Config
		want int
	}{
		{Config{}, 2},                    // no "ims": the old fallback
		{Config{IMSAPN: "IMS.ENTEL"}, 3}, // by name, any case
		{Config{IMSAPN: "ims.entel", IMSProfile: 5}, 5},
	} {
		m := fakeModem(map[string]string{"AT+CGDCONT?": out}, nil)
		cfg := tc.cfg
		if got := imsProfile(context.Background(), &cfg, m.link, quietLog()); got != tc.want {
			t.Errorf("%+v: profile %d, want %d", tc.cfg, got, tc.want)
		}
	}
	if !strings.EqualFold((&Config{}).imsAPN(), "ims") {
		t.Error("default APN")
	}
}

func regConfigForTest(t *testing.T, c *Config) reg.Config {
	t.Helper()
	return regConfig(c, identities{}, "", netip.MustParseAddr("10.0.0.2"), nil, "", quietLog())
}
