package main

import (
	"context"
	"strings"
	"testing"
)

func TestISIMChannelRead(t *testing.T) {
	for _, tt := range []struct {
		slot, result string
		ok           bool
	}{
		{"1", "+CGLA: 4,\"9000\"\r\nOK", true},
		{"1", "+CGLA: 4,9000\r\nOK", true},
		{"1", "+CGLA: 2,\"9000\"\r\nOK", false},
		{"1", "+CGLA: 4,\"xx00\"\r\nOK", false},
		{"1", "ERROR", false},
		{"2", "+CGLA: 4,9000\r\nOK", false},
		{"10", "+CGLA: 4,9000\r\nOK", false},
	} {
		calls := 0
		ch := &isimChannel{sid: 2, link: &ATLink{Run: func(_ context.Context, cmd string) (string, error) {
			calls++
			if cmd != "AT+QUIMSUB=1;+QUIMSUB?;+CGLA=2,10,\"00B0000001\"" {
				t.Fatal("unexpected command")
			}
			return "+QUIMSUB: " + tt.slot + "\r\n" + tt.result, nil
		}}}
		if _, err := ch.Transmit(context.Background(), []byte{0, 0xd6, 0, 0, 1}); err == nil {
			t.Fatal("did not reject write")
		}
		b, e := ch.Transmit(context.Background(), []byte{0, 0xb0, 0, 0, 1})
		if calls != 1 || (e == nil) != tt.ok || tt.ok && (len(b) != 2 || b[0] != 0x90 || b[1] != 0) {
			t.Errorf("case %+v", tt)
		}
	}
}
func TestISIMChannelClose(t *testing.T) {
	calls := 0
	ch := &isimChannel{sid: 3, link: &ATLink{Run: func(_ context.Context, cmd string) (string, error) {
		calls++
		if !strings.HasSuffix(cmd, ";+CCHC=3") {
			t.Fatal("unexpected command")
		}
		return "+QUIMSUB: 1\r\nOK\r\n", nil
	}}}
	if ch.Close() != nil || ch.Close() != nil || calls != 1 || ch.sid != 0 {
		t.Fatal("close not idempotent")
	}
	if validISIMField("bad\r\nheader") || validISIMField("") || !validISIMField("sip:user@example.org") {
		t.Fatal("field validation")
	}
}
