package main

import (
	"net"
	"testing"
)

func TestNeedsPDNAddress(t *testing.T) {
	for i, tc := range []struct {
		iface, local, want string
		need               bool
	}{
		{"rmnet_data1", "2001:db8::1", "2001:db8::2", true},
		{"rmnet_data1", "2001:db8::1", "2001:db8::1", false},
		{"rmnet_data1", "2001:db8::1", "2001:db8:1::2", false},
		{"rmnet_data1", "2001:db8::1", "", false},
		{"rmnet_data1", "2001:db8::1", "2001:db8::", false},
		{"rmnet_data1", "fe80::1", "fe80::2", false},
		{"rmnet_data1", "10.1.1.1", "10.1.1.2", false},
		{"lan", "2001:db8::1", "2001:db8::2", false},
	} {
		if needsPDNAddress(pdnEnv{iface: tc.iface, local: net.ParseIP(tc.local), assigned: net.ParseIP(tc.want)}) != tc.need {
			t.Errorf("case %d", i)
		}
	}
}
