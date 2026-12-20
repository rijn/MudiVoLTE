package main

// Discovery of the IMS PDN on the device: the rmnet_data* interface with the
// IMS address, the P-CSCF from +CGCONTRDP, P-Access-Network-Info from the
// serving cell.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Indirection layers that make the interface/address lookup testable.
type ifacesGetter func() ([]net.Interface, error)
type addrsGetter func(name string) ([]net.Addr, error)

var netIfaces ifacesGetter = net.Interfaces
var netAddrs addrsGetter = func(name string) ([]net.Addr, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	return iface.Addrs()
}

// defaultRouteIface returns the interface of the default route (the internet
// PDN), or "" when there is none. Replaced in tests.
var defaultRouteIface = func() string {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" {
			return f[0]
		}
	}
	return ""
}

// findIMSIface finds the interface with the IMS address of one family
// (v6: IPv6, else IPv4). cfgName is a specific name or "auto". In auto mode
// with a known PDN address (want, from CGCONTRDP) it looks for the interface
// with that address: the rmnet_dataN numbers of the internet and IMS PDNs
// swap places (§87). An IPv6 PDN owns a /64: when the host made its own
// interface identifier (SLAAC), an address of the same /64 does. Without an
// address it takes the first rmnet_data* with an address of the family that
// does not carry a default route.
func findIMSIface(cfgName string, want net.IP, v6 bool) (string, net.IP, error) {
	if cfgName != "" && cfgName != "auto" {
		ip, err := ifaceAddr(cfgName, v6, want)
		if err != nil {
			return "", nil, err
		}
		return readyAddr(cfgName, ip)
	}
	ifaces, err := netIfaces()
	if err != nil {
		return "", nil, err
	}
	internet := map[string]bool{defaultRouteIface(): true}
	if v6 {
		internet[defaultRouteIface6()] = true
	}
	var near string
	var nearIP net.IP
	for _, iface := range ifaces {
		if !strings.HasPrefix(iface.Name, "rmnet_data") {
			continue
		}
		if want != nil {
			ips, err := ifaceAddrs(iface.Name, v6)
			if err != nil {
				continue
			}
			for _, ip := range ips {
				switch {
				case ip.Equal(want):
					return readyAddr(iface.Name, ip)
				case v6 && near == "" && same64(ip, want):
					near, nearIP = iface.Name, ip
				}
			}
			continue
		}
		ip, err := ifaceAddr(iface.Name, v6, nil)
		if err != nil || ip == nil || internet[iface.Name] {
			continue
		}
		return readyAddr(iface.Name, ip)
	}
	if near != "" {
		return readyAddr(near, nearIP)
	}
	if want != nil {
		return "", nil, fmt.Errorf("no rmnet_data* has the IMS PDN address %s", want)
	}
	return "", nil, fmt.Errorf("no rmnet_data* IMS interface with an %s address", familyName(v6))
}

// readyAddr refuses an IPv6 address still in duplicate address detection
// (tentative) or one that failed it: a socket cannot bind to it yet, and
// the first REGISTER would fail on every P-CSCF. The caller tries again.
func readyAddr(name string, ip net.IP) (string, net.IP, error) {
	if ip.To4() == nil && addrTentative(name, ip) {
		return "", nil, fmt.Errorf("%s: the address %s is not ready yet (duplicate address detection)", name, ip)
	}
	return name, ip, nil
}

func same64(a, b net.IP) bool {
	a, b = a.To16(), b.To16()
	return a != nil && b != nil && a.To4() == nil && b.To4() == nil && string(a[:8]) == string(b[:8])
}

// addrTentative tells whether an IPv6 address of the interface is in
// duplicate address detection or failed it (IFA_F_TENTATIVE, IFA_F_DADFAILED
// in /proc/net/if_inet6). Replaced in tests.
var addrTentative = func(name string, ip net.IP) bool {
	b, err := os.ReadFile("/proc/net/if_inet6")
	if err != nil {
		return false
	}
	return inet6Tentative(string(b), name, ip)
}

func inet6Tentative(table, name string, ip net.IP) bool {
	hex := fmt.Sprintf("%x", []byte(ip.To16()))
	for _, line := range strings.Split(table, "\n") {
		// address, ifindex, prefix length, scope, flags, name
		f := strings.Fields(line)
		if len(f) == 6 && f[0] == hex && f[5] == name {
			flags, err := strconv.ParseUint(f[4], 16, 32)
			return err == nil && flags&(0x40|0x08) != 0
		}
	}
	return false
}

// defaultRouteIface6 is defaultRouteIface for IPv6: the interface of a
// default route in /proc/net/ipv6_route that is not a reject route.
// Replaced in tests.
var defaultRouteIface6 = func() string {
	b, err := os.ReadFile("/proc/net/ipv6_route")
	if err != nil {
		return ""
	}
	return ipv6DefaultIface(string(b))
}

func ipv6DefaultIface(table string) string {
	for _, line := range strings.Split(table, "\n") {
		// destination, its length, source, its length, next hop, metric,
		// refcount, use, flags, interface
		f := strings.Fields(line)
		if len(f) != 10 || f[0] != strings.Repeat("0", 32) || f[1] != "00" || f[9] == "lo" {
			continue
		}
		if flags, err := strconv.ParseUint(f[8], 16, 32); err == nil && flags&0x0200 == 0 { // RTF_REJECT
			return f[9]
		}
	}
	return ""
}

func familyName(v6 bool) string {
	if v6 {
		return "IPv6"
	}
	return "IPv4"
}

// ifaceAddrs returns the addresses of the family on the interface. Only
// global unicast IPv6 addresses count: the link-local one reaches no P-CSCF.
func ifaceAddrs(name string, v6 bool) ([]net.IP, error) {
	addrs, err := netAddrs(name)
	if err != nil {
		return nil, err
	}
	var out []net.IP
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP
		if ip4 := ip.To4(); ip4 != nil {
			if v6 {
				continue
			}
			ip = ip4
		} else if !v6 || !ip.IsGlobalUnicast() {
			continue
		}
		out = append(out, ip)
	}
	return out, nil
}

// ifaceAddr returns an address of the family on the interface: want when
// the interface has it, else the first one.
func ifaceAddr(name string, v6 bool, want net.IP) (net.IP, error) {
	ips, err := ifaceAddrs(name, v6)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if want != nil && ip.Equal(want) {
			return ip, nil
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%s has no %s address", name, familyName(v6))
	}
	return ips[0], nil
}

// hasAddr tells whether the interface still has the address.
func hasAddr(name string, ip net.IP) bool {
	got, err := ifaceAddr(name, ip.To4() == nil, ip)
	return err == nil && got.Equal(ip)
}

// pdnInfo is what the modem knows about the active PDN, per family. An
// IPv4v6 PDN is reported as two lines, one per family; an IPv6-only one has
// no IPv4 part at all.
type pdnInfo struct {
	APN    string
	Local  net.IP // IPv4
	PCSCF  []net.IP
	Local6 net.IP
	PCSCF6 []net.IP
}

// parseCGCONTRDP parses a +CGCONTRDP reply (TS 27.007 §10.1.23) by position:
// <cid>,<bearer_id>,<apn>,<local_addr[.mask]>,<gw>,<dns1>,<dns2>,<pcscf1>,<pcscf2>,…
// A live reply (§75, the DNS addresses replaced with documentation ones):
// 2,6,"ims","198.51.100.20",,"203.0.113.105","203.0.113.106","192.0.2.20",
// "192.0.2.28": the gateway is empty, the
// P-CSCFs come after the DNS servers. There can be several lines (IPv4/IPv6,
// extra P-CSCF pairs): the addresses are collected from all of them, per
// family, without duplicates, in the modem's order.
func parseCGCONTRDP(out string) pdnInfo {
	var info pdnInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "+CGCONTRDP:") {
			continue
		}
		var f []string
		for _, v := range strings.Split(line[len("+CGCONTRDP:"):], ",") {
			f = append(f, strings.Trim(strings.TrimSpace(v), "\""))
		}
		if len(f) > 2 && info.APN == "" {
			info.APN = f[2]
		}
		if len(f) > 3 {
			if ip := ipField(f[3]); ip == nil {
			} else if ip.To4() != nil && info.Local == nil {
				info.Local = ip
			} else if ip.To4() == nil && info.Local6 == nil {
				info.Local6 = ip
			}
		}
		for k := 7; k <= 8 && k < len(f); k++ {
			ip := ipField(f[k])
			if ip == nil || seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			if ip.To4() != nil {
				info.PCSCF = append(info.PCSCF, ip)
			} else {
				info.PCSCF6 = append(info.PCSCF6, ip)
			}
		}
	}
	return info
}

// ipField returns the address of a CGCONTRDP field, IPv4 as 4 bytes and
// IPv6 as 16. The modem writes IPv4 as "a.b.c.d", maybe with "/len" or the
// mask in dotted form ("a.b.c.d.m.m.m.m"), and IPv6 by default (AT+CGPIAF
// 0) as 16 dotted decimal bytes, maybe followed by 16 more of the mask, or
// in colon notation, maybe with the mask after a space (TS 27.007
// §10.1.23, §10.1.31). Empty, unspecified,
// loopback and link-local addresses give nil.
func ipField(s string) net.IP {
	// The mask may follow: "/len", or with AT+CGPIAF subnet notation 0 the
	// mask itself after a space (TS 27.007 §10.1.31).
	if i := strings.IndexAny(s, "/ "); i >= 0 {
		s = s[:i]
	}
	var ip net.IP
	if strings.Contains(s, ":") {
		ip = net.ParseIP(s)
	} else {
		parts := strings.Split(s, ".")
		switch len(parts) {
		case 4, 8:
			ip = net.ParseIP(strings.Join(parts[:4], ".")).To4()
		case 16, 32:
			ip = make(net.IP, 16)
			for i := range ip {
				n, err := strconv.Atoi(parts[i])
				if err != nil || n < 0 || n > 255 {
					return nil
				}
				ip[i] = byte(n)
			}
		}
	}
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return nil
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4
	}
	return ip
}

// parseIMSProfile returns the cid of the profile with APN "ims" from a
// +CGDCONT? reply; 0 when not found.
func parseIMSProfile(out string) int { return parseProfileFor(out, "ims") }

// parseProfileFor returns the cid of the CGDCONT profile with this APN, or 0.
func parseProfileFor(out, apn string) int {
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "+CGDCONT:") {
			continue
		}
		f := strings.Split(line[len("+CGDCONT:"):], ",")
		if len(f) < 3 || !strings.EqualFold(strings.Trim(strings.TrimSpace(f[2]), "\""), apn) {
			continue
		}
		if cid, err := strconv.Atoi(strings.TrimSpace(f[0])); err == nil && cid > 0 {
			return cid
		}
	}
	return 0
}

// servingCellANI builds P-Access-Network-Info from the live cell
// (AT+QENG="servingcell"). Format (TS 24.229 §7.2A.4):
// access-type;utran-cell-id-3gpp=PLMN+TAC+ECI, where PLMN is 5-6 digits, TAC
// 4 hex digits and ECI 7 hex digits (11 hex digits in total after the PLMN).
// The QENG reply format varies (the state/RAT field is sometimes there and
// sometimes not: transient modem states), so we parse by the "LTE" TOKEN, not
// by indices, and make up to 3 attempts with a pause.
func servingCellANI(ctx context.Context, link *ATLink) (string, error) {
	var out string
	var err error
	const cmd = `AT+QENG="servingcell"`
	for attempt := 1; attempt <= 3; attempt++ {
		out, err = link.query(ctx, cmd)
		if err != nil {
			return "", err
		}
		ani, perr := parseQENGANI(out)
		if perr == nil {
			return ani, nil
		}
		if attempt == 3 {
			return "", fmt.Errorf("QENG (attempt 3): %w; raw reply: %.160q", perr, out)
		}
		if err := sleepCtx(ctx, 3*time.Second); err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("QENG: unreachable")
}

// padHex pads a hex field of QENG to n digits.
func padHex(v string, n int) (string, error) {
	v = strings.ToUpper(v)
	if len(v) > n || !isHex(v) {
		return "", fmt.Errorf("%q is not hex of at most %d digits", v, n)
	}
	return strings.Repeat("0", n-len(v)) + v, nil
}

// padMNC gives a one-digit MNC its leading 0: the PLMN in the cell ID has
// an MNC of 2 or 3 digits (TS 23.003), and a modem may print "1" for "01".
func padMNC(mnc string) string {
	if len(mnc) == 1 {
		return "0" + mnc
	}
	return mnc
}

// nrSAANI builds P-Access-Network-Info on a 5G standalone cell from the
// fields after "NR5G-SA": duplex, MCC, MNC, cellID (NCI), PCID, TAC, ...
// (RG650V AT manual, AT+QENG="servingcell"). Format (TS 24.229 §7.2A.4,
// item 11): 3GPP-NR-FDD|TDD;utran-cell-id-3gpp=MCC+MNC+TAC (6 hex)+NCI
// (9 hex).
func nrSAANI(f []string) (string, error) {
	if len(f) < 6 {
		return "", fmt.Errorf("NR5G-SA entry with too few fields: %v", f)
	}
	duplex := strings.ToUpper(f[0])
	if duplex != "FDD" && duplex != "TDD" {
		return "", fmt.Errorf("duplex is neither FDD nor TDD: %q", f[0])
	}
	mcc, mnc := f[1], padMNC(f[2])
	if !allDigits(mcc) || !allDigits(mnc) {
		return "", fmt.Errorf("PLMN is not digits: %q%q", mcc, mnc)
	}
	nci, err := padHex(f[3], 9)
	if err != nil {
		return "", err
	}
	tac, err := padHex(f[5], 6)
	if err != nil {
		return "", err
	}
	return "3GPP-NR-" + duplex + ";utran-cell-id-3gpp=" + mcc + mnc + tac + nci, nil
}

func parseQENGANI(out string) (string, error) {
	// Single-line format: +QENG: "servingcell",<state>,"LTE",<duplex>,…
	// Multi-line (EN-DC, LTE+NR5G-NSA): "servingcell",<state> on a line of its
	// own, then +QENG: "LTE",<duplex>,… and +QENG: "NR5G-NSA",… (§85). The fields
	// of all +QENG lines are joined: the order after "LTE" is the same.
	var s []string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "+QENG:") {
			continue
		}
		for _, f := range strings.Split(line[len("+QENG:"):], ",") {
			s = append(s, strings.Trim(strings.TrimSpace(f), "\" "))
		}
	}
	if len(s) == 0 {
		return "", errors.New("no +QENG in the reply")
	}
	ratIdx := -1
	for k, v := range s {
		if v == "LTE" {
			ratIdx = k
			break
		}
	}
	if ratIdx < 0 {
		for k, v := range s {
			if v == "NR5G-SA" {
				return nrSAANI(s[k+1:])
			}
		}
	}
	// After "LTE": duplex, MCC, MNC, cellID, PCID, EARFCN, band, UL bw, DL bw, TAC.
	if ratIdx < 0 || ratIdx+10 >= len(s) {
		return "", fmt.Errorf("no LTE or NR5G-SA entry, or too few fields: %v", firstN(s, 6))
	}
	duplex := strings.ToUpper(s[ratIdx+1])
	if duplex != "FDD" && duplex != "TDD" {
		return "", fmt.Errorf("duplex is neither FDD nor TDD: %q", s[ratIdx+1])
	}
	mcc, mnc, eci := s[ratIdx+2], padMNC(s[ratIdx+3]), s[ratIdx+4]
	tac := s[ratIdx+10] // before §85 this was the EARFCN (+6) by mistake; the network accepted it
	if !allDigits(mcc) || !allDigits(mnc) {
		return "", fmt.Errorf("PLMN is not digits: %q%q", mcc, mnc)
	}
	eciHex, err := padHex(eci, 7)
	if err != nil {
		return "", err
	}
	tacHex, err := padHex(tac, 4)
	if err != nil {
		return "", err
	}
	cellID := mcc + mnc + tacHex + eciHex
	return "3GPP-E-UTRAN-" + duplex + ";utran-cell-id-3gpp=" + cellID, nil
}

func firstN(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789ABCDEF", c) {
			return false
		}
	}
	return len(s) > 0
}
