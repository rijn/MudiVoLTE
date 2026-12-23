package sipnet

import (
	"strings"

	"github.com/emiago/sipgo/sip"
)

// repairVia puts right the Via parameters of a parsed request when one of
// them has a quoted value. sipgo 1.7.2 misreads those: from
//
//	Via: SIP/2.0/TCP [2001:db8::1]:6060;oc-algo="loss";oc;branch=z9hG4bKx
//
// (RFC 7339, sent by the P-CSCF of an operator in Germany) it made a Via
// that every response of ours carried back as
// `...;branch=z9hG4bKx=loss;;oc;branch=z9hG4bKx`. The P-CSCF matched no
// transaction to such a response and dropped it: the caller of an answered
// incoming call kept hearing the ringing, and no sound came (issue #1).
// The parameters are read again from the frame, in their order, and a
// quoted one is kept as it was written.
func repairVia(req *sip.Request, frame []byte) {
	raw := rawVias(frame)
	hops := req.GetHeaders("Via")
	if len(raw) != len(hops) {
		return
	}
	for i, h := range hops {
		via, ok := h.(*sip.ViaHeader)
		if !ok || !strings.Contains(raw[i], `"`) {
			continue
		}
		_, rest, _ := strings.Cut(raw[i], ";")
		params := sip.NewParams()
		for _, p := range splitOutsideQuotes(rest, ';') {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			k, v, _ := strings.Cut(p, "=")
			if strings.Contains(v, `"`) {
				// The whole parameter as the key: written back untouched.
				params = append(params, sip.HeaderKV{K: p})
				continue
			}
			params = append(params, sip.HeaderKV{K: strings.TrimSpace(k), V: strings.TrimSpace(v)})
		}
		via.Params = params
	}
}

// rawVias lists the Via hops of a framed message as they were written: one
// per hop, in order, whether they came on one line or several.
func rawVias(frame []byte) []string {
	head, _, _ := strings.Cut(string(frame), "\r\n\r\n")
	var out []string
	for _, line := range strings.Split(head, "\r\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if name = strings.TrimSpace(name); !strings.EqualFold(name, "Via") && !strings.EqualFold(name, "v") {
			continue
		}
		for _, hop := range splitOutsideQuotes(value, ',') {
			if hop = strings.TrimSpace(hop); hop != "" {
				out = append(out, hop)
			}
		}
	}
	return out
}

// splitOutsideQuotes splits s at sep, except inside a quoted string.
func splitOutsideQuotes(s string, sep byte) []string {
	var out []string
	quoted, start := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && quoted:
			i++
		case s[i] == '"':
			quoted = !quoted
		case s[i] == sep && !quoted:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}
