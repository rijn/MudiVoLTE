package main

import (
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func recordIP(t *testing.T) *[]string {
	t.Helper()
	var calls []string
	old := runIP
	runIP = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}
	t.Cleanup(func() { runIP = old })
	return &calls
}

// Host routes are /32 for IPv4 and /128 for IPv6: "/32" after an IPv6
// address is a 32-bit prefix, and the kernel would route a whole /32 of the
// operator into the IMS PDN. Over IPv6 everything from our IMS address
// goes through the IMS interface by a rule of its own.
func TestHostRoutes(t *testing.T) {
	calls := recordIP(t)
	r, err := addHostRoutes("rmnet_data1", net.ParseIP("10.1.2.3"), []net.IP{net.ParseIP("10.9.9.9")})
	if err != nil {
		t.Fatal(err)
	}
	r.remove()
	want := "route replace 10.9.9.9/32 dev rmnet_data1|route del 10.9.9.9/32 dev rmnet_data1"
	if got := strings.Join(*calls, "|"); got != want {
		t.Errorf("IPv4:\n got %s\nwant %s", got, want)
	}

	*calls = nil
	r, err = addHostRoutes("rmnet_data1", net.ParseIP("2001:db8:2::7"),
		[]net.IP{net.ParseIP("2001:db8:9::1"), net.ParseIP("2001:db8:9::2")})
	if err != nil {
		t.Fatal(err)
	}
	r.remove()
	want = strings.Join([]string{
		"route replace 2001:db8:9::1/128 dev rmnet_data1",
		"route replace 2001:db8:9::2/128 dev rmnet_data1",
		"-6 rule del pref 4990", // a leftover of a daemon that was killed
		"-6 route replace default dev rmnet_data1 table 7090",
		"-6 rule add from 2001:db8:2::7/128 lookup 7090 pref 4990",
		"route del 2001:db8:9::1/128 dev rmnet_data1",
		"route del 2001:db8:9::2/128 dev rmnet_data1",
		"-6 rule del pref 4990",
		"-6 rule del pref 4990",
		"-6 rule del pref 4990",
		"-6 rule del pref 4990",
		"-6 rule del pref 4990",
		"-6 rule del pref 4990",
		"-6 rule del pref 4990",
		"-6 rule del pref 4990",
		"-6 route flush table 7090",
	}, "|")
	got := strings.Join(*calls, "|")
	// The recorder never fails, so dropRules runs its full eight rounds.
	got = strings.Replace(got, strings.Repeat("-6 rule del pref 4990|", 7), "", 1)
	if got != want {
		t.Errorf("IPv6:\n got %s\nwant %s", got, want)
	}
}

// RTP to the SBC goes out of a socket bound to the IMS interface. IPv4
// sends without a route through it; IPv6 needs one (ENETUNREACH otherwise),
// and the SBC is not one of the P-CSCFs. Needs a network namespace of its
// own, lo playing the IMS interface:
//
//	go test -c -o /dev/shm/imsd.test . && MUDI_NETNS=1 unshare -rn /dev/shm/imsd.test -test.run TestIMSMediaRoute -test.v
func TestIMSMediaRoute(t *testing.T) {
	if os.Getenv("MUDI_NETNS") != "1" {
		t.Skip("needs a network namespace: MUDI_NETNS=1 unshare -rn <test binary> -test.run TestIMSMediaRoute")
	}
	for _, args := range [][]string{
		{"link", "set", "lo", "up"},
		{"addr", "add", "10.1.2.3/32", "dev", "lo"},
		{"-6", "addr", "add", "2001:db8:2::7/64", "dev", "lo", "nodad"},
	} {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("ip %v: %v: %s", args, err, out)
		}
	}
	for _, tc := range []struct{ ue, pcscf, sbc string }{
		{"10.1.2.3", "10.9.9.9", "192.0.2.50:5004"},
		{"2001:db8:2::7", "2001:db8:9::1", "[3fff:77::50]:5004"}, // outside every route but the rule
	} {
		r, err := addHostRoutes("lo", net.ParseIP(tc.ue), []net.IP{net.ParseIP(tc.pcscf)})
		if err != nil {
			t.Fatalf("%s: %v", tc.ue, err)
		}
		st := &netStack{ue: netip.MustParseAddr(tc.ue), iface: "lo"}
		c, err := st.bindRTP()
		if err != nil {
			t.Fatalf("%s: bindRTP: %v", tc.ue, err)
		}
		_, err = c.WriteToUDPAddrPort(make([]byte, 32), netip.MustParseAddrPort(tc.sbc))
		c.Close()
		r.remove()
		if err != nil {
			t.Errorf("UE %s: RTP to the SBC %s: %v", tc.ue, tc.sbc, err)
		}
	}
	if out, _ := exec.Command("ip", "-6", "rule").CombinedOutput(); strings.Contains(string(out), "7090") {
		t.Errorf("the IMS rule outlived the session:\n%s", out)
	}
}
