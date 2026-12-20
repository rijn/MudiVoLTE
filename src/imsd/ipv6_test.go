package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

// The IMS PDN of issue #1: an operator whose IMS APN is IPv6 only. The
// line must register over IPv6 there and keep IPv4 wherever the PDN has it.
func TestDiscoverPDNFamilies(t *testing.T) {
	oldIf, oldAd, oldDef := netIfaces, netAddrs, defaultRouteIface
	defer func() { netIfaces, netAddrs, defaultRouteIface = oldIf, oldAd, oldDef }()
	var imsAddrs []net.Addr
	netIfaces = func() ([]net.Interface, error) {
		return []net.Interface{{Name: "rmnet_data0"}, {Name: "rmnet_data1"}}, nil
	}
	netAddrs = func(name string) ([]net.Addr, error) {
		switch name {
		case "rmnet_data0":
			return []net.Addr{&net.IPNet{IP: net.ParseIP("10.181.173.198")}}, nil
		case "rmnet_data1":
			return imsAddrs, nil
		}
		return nil, errors.New("no such interface")
	}
	defaultRouteIface = func() string { return "rmnet_data0" }
	v4 := &net.IPNet{IP: net.ParseIP("10.1.2.3")}
	v6 := &net.IPNet{IP: net.ParseIP("2001:db8:2::7")}
	ll := &net.IPNet{IP: net.ParseIP("fe80::7")}
	const (
		line4 = "+CGCONTRDP: 2,5,\"ims\",\"10.1.2.3\",,,,\"10.9.9.9\"\r\n"
		line6 = "+CGCONTRDP: 2,5,\"ims\",\"32.1.13.184.0.2.0.0.0.0.0.0.0.0.0.7\",,,,\"32.1.13.184.0.9.0.0.0.0.0.0.0.0.0.1\"\r\n"
	)
	for _, tc := range []struct {
		name, reply, family string
		pcscf               []string
		addrs               []net.Addr
		wantIP, wantPCSCF   string
		wantErr             string
	}{
		{name: "IPv4 only, as before", reply: line4, addrs: []net.Addr{v4}, wantIP: "10.1.2.3", wantPCSCF: "10.9.9.9"},
		{name: "IPv4v6 keeps IPv4", reply: line4 + line6, addrs: []net.Addr{v4, ll, v6}, wantIP: "10.1.2.3", wantPCSCF: "10.9.9.9"},
		{name: "IPv6 only", reply: line6, addrs: []net.Addr{ll, v6}, wantIP: "2001:db8:2::7", wantPCSCF: "2001:db8:9::1"},
		{name: "IPv4v6, ims_family ipv6", reply: line4 + line6, family: "ipv6", addrs: []net.Addr{v4, v6}, wantIP: "2001:db8:2::7", wantPCSCF: "2001:db8:9::1"},
		{name: "IPv4 P-CSCF from the config, IPv6-only PDN", reply: line6, pcscf: []string{"10.9.9.9"}, addrs: []net.Addr{v6}, wantIP: "2001:db8:2::7", wantPCSCF: "2001:db8:9::1"},
		{name: "IPv6 P-CSCF from the config", reply: line6, pcscf: []string{"2001:db8:9::5"}, addrs: []net.Addr{v6}, wantIP: "2001:db8:2::7", wantPCSCF: "2001:db8:9::5"},
		{name: "only a link-local address", reply: line6, addrs: []net.Addr{ll}, wantErr: "IPv6"},
		{name: "ims_family ipv4 on an IPv6-only PDN", reply: line6, family: "ipv4", addrs: []net.Addr{v6}, wantErr: "IPv4"},
		{name: "a bad ims_family", reply: line4, family: "ipx", addrs: []net.Addr{v4}, wantErr: "ims_family"},
	} {
		imsAddrs = tc.addrs
		cfg := defaultConfig()
		cfg.IMSFamily, cfg.PCSCF = tc.family, tc.pcscf
		m := fakeModem(map[string]string{"AT+CGCONTRDP=2": tc.reply + "OK"}, nil)
		env, err := discoverPDN(context.Background(), cfg, m.link, 2, quietLog())
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: got %+v, %v; want an error about %s", tc.name, env, err, tc.wantErr)
			}
			continue
		}
		if err != nil || env.iface != "rmnet_data1" || !env.local.Equal(net.ParseIP(tc.wantIP)) ||
			len(env.pcscf) != 1 || !env.pcscf[0].Equal(net.ParseIP(tc.wantPCSCF)) {
			t.Errorf("%s: %+v, %v", tc.name, env, err)
		}
	}
}

// The SAs join the UE and the P-CSCF: a P-CSCF of the other family is left
// out, and an IPv4 address is IPv4, not IPv4-mapped IPv6.
func TestRegConfigFamilies(t *testing.T) {
	cfg := defaultConfig()
	ids := identities{IMPI: "i", IMPU: "sip:i@d", Domain: "d"}
	pcscf := []net.IP{net.ParseIP("10.9.9.9"), net.ParseIP("2001:db8:9::1"), net.ParseIP("2001:db8:9::2")}

	rc := regConfig(cfg, ids, "0", addrOf(net.ParseIP("2001:db8:2::7")), pcscf, "", quietLog())
	if rc.PCSCF != netip.MustParseAddrPort("[2001:db8:9::1]:5060") || len(rc.PCSCFFallback) != 1 {
		t.Errorf("IPv6 UE: %v %v", rc.PCSCF, rc.PCSCFFallback)
	}
	rc = regConfig(cfg, ids, "0", addrOf(net.ParseIP("10.1.2.3")), pcscf, "", quietLog())
	if rc.PCSCF != netip.MustParseAddrPort("10.9.9.9:5060") || len(rc.PCSCFFallback) != 0 || !rc.UEAddr.Is4() {
		t.Errorf("IPv4 UE: %v %v %v", rc.UEAddr, rc.PCSCF, rc.PCSCFFallback)
	}
}
