package sipnet

import "testing"

func TestHostOf(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.0.7:5060":      "10.0.0.7",
		"[2001:db8::7]:5060": "2001:db8::7",
		"ims.test:5060":      "ims.test",
		"ims.test":           "ims.test",
	} {
		if got := HostOf(in); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", in, got, want)
		}
	}
}
