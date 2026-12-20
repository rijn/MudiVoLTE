package dspvoice

import "testing"

// Replies of an RG650V with its own IMS on: idle, ringing, in a call.
func TestParseCLCC(t *testing.T) {
	idle := "\r\n+CLCC: 1,1,0,1,0,\"\",128\r\n+CLCC: 2,1,0,1,0,\"\",128\r\n\r\nOK\r\n"
	if calls, ok := ParseCLCC(idle); !ok || len(calls) != 0 {
		t.Errorf("idle: %v %v", calls, ok)
	}
	ring := "\r\n+CLCC: 2,1,0,1,0,\"\",128\r\n+CLCC: 4,1,4,0,0,\"+995599000000\",145\r\n+CLCC: 3,1,0,1,0,\"\",128\r\n\r\nOK\r\n"
	calls, ok := ParseCLCC(ring)
	if !ok || len(calls) != 1 || !calls[0].Incoming || calls[0].State != ModemIncoming || calls[0].Number != "+995599000000" || calls[0].Index != 4 {
		t.Errorf("ringing: %+v %v", calls, ok)
	}
	calls, _ = ParseCLCC("+CLCC: 4,0,3,0,0,\"0611234567\",129\r\n\r\nOK\r\n")
	if len(calls) != 1 || calls[0].Incoming || calls[0].State != ModemAlerting {
		t.Errorf("alerting: %+v", calls)
	}
	for _, bad := range []string{"", "ERROR\r\n", "+CME ERROR: 100\r\n", "+CLCC: 4,1,0,0,0\r\n"} {
		if _, ok := ParseCLCC(bad); ok {
			t.Errorf("%q read as a complete list", bad)
		}
	}
}
