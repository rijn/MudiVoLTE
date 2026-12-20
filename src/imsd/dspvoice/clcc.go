package dspvoice

import (
	"regexp"
	"strconv"
)

// The modem's own calls are followed by its call list (AT+CLCC).

// ModemCall is one voice call in the modem's list.
type ModemCall struct {
	Index    int
	Incoming bool
	State    ModemCallState
	Number   string
}

// ModemCallState is the state column of the list (3GPP TS 27.007, +CLCC).
type ModemCallState int

const (
	ModemActive ModemCallState = iota
	ModemHeld
	ModemDialing
	ModemAlerting // outgoing, the far end rings
	ModemIncoming
	ModemWaiting
)

var clccRow = regexp.MustCompile(`\+CLCC:\s*(\d+),\s*([01]),\s*([0-5]),\s*(\d+),\s*[01](?:,\s*"([^"]*)")?`)
var clccEnd = regexp.MustCompile(`(?m)^OK\s*$`)

// ParseCLCC reads the reply to AT+CLCC. ok is false when the reply is not a
// complete list: an empty list then must not be taken for "no calls". Rows
// of data mode are left out; the modem always lists some.
func ParseCLCC(reply string) (calls []ModemCall, ok bool) {
	if !clccEnd.MatchString(reply) {
		return nil, false
	}
	for _, m := range clccRow.FindAllStringSubmatch(reply, -1) {
		if m[4] != "0" {
			continue
		}
		index, _ := strconv.Atoi(m[1])
		state, _ := strconv.Atoi(m[3])
		calls = append(calls, ModemCall{Index: index, Incoming: m[2] == "1", State: ModemCallState(state), Number: m[5]})
	}
	return calls, true
}
