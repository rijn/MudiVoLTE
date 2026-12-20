package main

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
)

// fakeRmnet stands in for the interfaces of the device.
func fakeRmnet(t *testing.T, addrs map[string][]string, def4, def6 string) {
	t.Helper()
	oldIf, oldAd, oldDef, oldDef6, oldTent := netIfaces, netAddrs, defaultRouteIface, defaultRouteIface6, addrTentative
	t.Cleanup(func() {
		netIfaces, netAddrs, defaultRouteIface, defaultRouteIface6, addrTentative = oldIf, oldAd, oldDef, oldDef6, oldTent
	})
	var names []string
	for name := range addrs {
		names = append(names, name)
	}
	slices.Sort(names)
	netIfaces = func() ([]net.Interface, error) {
		var out []net.Interface
		for _, n := range names {
			out = append(out, net.Interface{Name: n})
		}
		return out, nil
	}
	netAddrs = func(name string) ([]net.Addr, error) {
		ips, ok := addrs[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		var out []net.Addr
		for _, ip := range ips {
			out = append(out, &net.IPNet{IP: net.ParseIP(ip)})
		}
		return out, nil
	}
	defaultRouteIface = func() string { return def4 }
	defaultRouteIface6 = func() string { return def6 }
	addrTentative = func(string, net.IP) bool { return false }
}

// AT+CGPIAF=1 changes the address format only; with subnet notation 0 the
// mask follows the address after a space (TS 27.007 §10.1.31).
func TestCGCONTRDPMaskAfterASpace(t *testing.T) {
	for _, field := range []string{
		"2001:DB8:2:0:0:0:0:7 FFFF:FFFF:FFFF:FFFF:0:0:0:0",
		"2001:0DB8:0002:0000:0000:0000:0000:0007 FFFF:FFFF:FFFF:FFFF:0000:0000:0000:0000",
		"2001:DB8:2::7 FFFF:FFFF:FFFF:FFFF::",
		"2001:DB8:2::7/64",
		"32.1.13.184.0.2.0.0.0.0.0.0.0.0.0.7 255.255.255.255.255.255.255.255.0.0.0.0.0.0.0.0",
	} {
		info := parseCGCONTRDP("+CGCONTRDP: 2,5,\"ims\",\"" + field + "\",,,,\"2001:DB8:9:0:0:0:0:1\"\r\nOK")
		if !info.Local6.Equal(net.ParseIP("2001:db8:2::7")) {
			t.Errorf("%q: Local6 = %v", field, info.Local6)
		}
	}
}

// The internet on another uplink (cable, the cellular connection kept as
// GL's backup): the internet PDN's interface has a global IPv6 address too
// and carries no IPv4 default route. The address from CGCONTRDP picks the
// IMS interface.
func TestIPv6IMSInterface(t *testing.T) {
	fakeRmnet(t, map[string][]string{
		"rmnet_data0": {"10.181.173.198", "2001:db8:1::5"},
		"rmnet_data1": {"fe80::1", "2001:db8:2::7"},
	}, "eth0", "eth0")
	m := fakeModem(map[string]string{
		"AT+CGCONTRDP=2": "+CGCONTRDP: 2,5,\"ims\",\"2001:DB8:2:0:0:0:0:7 FFFF:FFFF:FFFF:FFFF:0:0:0:0\",,,,\"2001:DB8:9:0:0:0:0:1\"\r\nOK",
	}, nil)
	cfg := defaultConfig()
	env, err := discoverPDN(context.Background(), cfg, m.link, 2, quietLog())
	if err != nil || env.iface != "rmnet_data1" || !env.local.Equal(net.ParseIP("2001:db8:2::7")) {
		t.Errorf("IMS PDN: %s %v, %v", env.iface, env.local, err)
	}

	// The host formed its own interface identifier: the modem's address
	// is on no interface, an address of its /64 is.
	fakeRmnet(t, map[string][]string{
		"rmnet_data0": {"10.181.173.198", "2001:db8:1::5"},
		"rmnet_data1": {"2001:db8:2:0:a8bb:ccff:fedd:eeff"},
	}, "rmnet_data0", "rmnet_data0")
	if name, ip, err := findIMSIface("auto", net.ParseIP("2001:db8:2::7"), true); err != nil || name != "rmnet_data1" ||
		!ip.Equal(net.ParseIP("2001:db8:2:0:a8bb:ccff:fedd:eeff")) {
		t.Errorf("an address of the PDN's /64: %s %v, %v", name, ip, err)
	}

	// No address from the modem: the interfaces with a default route of
	// either family are the internet's.
	fakeRmnet(t, map[string][]string{
		"rmnet_data0": {"2001:db8:1::5"},
		"rmnet_data1": {"2001:db8:2::7"},
	}, "eth0", "rmnet_data0")
	if name, _, err := findIMSIface("auto", nil, true); err != nil || name != "rmnet_data1" {
		t.Errorf("without an address from the modem: %s, %v", name, err)
	}
}

// An address in duplicate address detection cannot be bound yet: it is not
// taken (the wait for the PDN tries again a little later).
func TestIPv6TentativeAddress(t *testing.T) {
	fakeRmnet(t, map[string][]string{"rmnet_data1": {"2001:db8:2::7"}}, "rmnet_data0", "")
	addrTentative = func(string, net.IP) bool { return true }
	if _, _, err := findIMSIface("auto", net.ParseIP("2001:db8:2::7"), true); err == nil ||
		!strings.Contains(err.Error(), "not ready") {
		t.Errorf("a tentative address: %v", err)
	}
	table := "20010db8000200000000000000000007 0c 40 00 40 rmnet_data1\n" +
		"20010db8000200000000000000000008 0c 40 00 80 rmnet_data1\n" +
		"20010db8000200000000000000000009 0c 40 00 88 rmnet_data1\n"
	for ip, want := range map[string]bool{"2001:db8:2::7": true, "2001:db8:2::8": false, "2001:db8:2::9": true} {
		if got := inet6Tentative(table, "rmnet_data1", net.ParseIP(ip)); got != want {
			t.Errorf("%s: tentative %v, want %v", ip, got, want)
		}
	}
}

func TestIPv6DefaultIface(t *testing.T) {
	table := "00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 ffffffff 00000001 00000000 00200200       lo\n" +
		"20010db8000100000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001 rmnet_data0\n" +
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 rmnet_data0\n"
	if got := ipv6DefaultIface(table); got != "rmnet_data0" {
		t.Errorf("default route through %q", got)
	}
}

// A family the PDN does not have is a setting to change: the session ends
// without a strike, and the radio is not restarted for it. A value that is
// none of the three ends no better.
func TestIMSFamilyMismatchKeepsTheRadio(t *testing.T) {
	fakeRmnet(t, map[string][]string{
		"rmnet_data0": {"10.181.173.198"},
		"rmnet_data1": {"2001:db8:2::7"},
	}, "rmnet_data0", "")
	answers := map[string]string{"AT+CGCONTRDP=2": "+CGCONTRDP: 2,5,\"ims\",\"32.1.13.184.0.2.0.0.0.0.0.0.0.0.0.7\",,,,\"32.1.13.184.0.9.0.0.0.0.0.0.0.0.0.1\"\r\nOK"}
	for _, family := range []string{"IPv6", "ipv4"} {
		cfg := defaultConfig()
		cfg.IMSProfile, cfg.IMSFamily = 2, family
		cfg.DSIHelper, _ = writeFakeHelper(t, `echo '{"v":1,"event":"library"}'
echo '{"v":1,"event":"ready","pid":1,"subscription":1,"profile":2,"family":"'"$3"'","tries":1}'
echo '{"v":1,"event":"net_up"}'
cat >/dev/null
echo '{"v":1,"event":"stopping","signal":0}'
`)
		_, cmds, st := runLoopWith(t, cfg, 3, answers)
		if slices.Contains(cmds, "AT+CFUN=4") {
			t.Errorf("ims_family %q: the radio was restarted for a setting (last error %q)", family, st.LastError)
		}
		if !strings.Contains(st.LastError, "ims_family") {
			t.Errorf("ims_family %q: the status does not say what to change: %q", family, st.LastError)
		}
	}
	var fm *familyMismatch
	if err := (pdnInfo{Local: net.ParseIP("10.0.0.1")}).checkFamily("ipv6"); !errors.As(err, &fm) {
		t.Errorf("ipv6 on an IPv4 PDN: %v", err)
	}
	if err := (pdnInfo{Local: net.ParseIP("10.0.0.1"), Local6: net.ParseIP("2001:db8::1")}).checkFamily("ipv6"); err != nil {
		t.Errorf("ipv6 on an IPv4v6 PDN: %v", err)
	}
}
