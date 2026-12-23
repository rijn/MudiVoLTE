package main

import (
	"context"
	"testing"
)

func TestSAStatus(t *testing.T) {
	for _, v := range []struct {
		act, eps, nr string
		want         bool
	}{
		{"11", "0", "1", true}, {"11", "0", "5", true}, {"11", "0", "3", false}, {"11", "0", "2", false}, {"11", "0", "", false}, {"7", "1", "", true}, {"7", "0", "1", false}, {"11", "1", "0", true},
	} {
		m := fakeModem(map[string]string{"AT+CEREG?": "+CEREG: 0," + v.eps, "AT+COPS?": "+COPS: 0,0,\"Op\"," + v.act, "AT+C5GREG?": "+C5GREG: 0," + v.nr}, nil)
		yes, _, err := m.radio(context.Background())
		if err != nil || yes != v.want {
			t.Fatalf("case %+v got %t err %v", v, yes, err)
		}
	}
}
