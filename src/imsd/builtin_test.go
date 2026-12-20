package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func builtinService(t *testing.T, ims string) (*service, *modemLine) {
	t.Helper()
	m := fakeModem(map[string]string{
		`AT+QCFG="ims"`: "+QCFG: \"ims\"," + ims + "\r\nOK",
		"AT+CFUN?":      "+CFUN: 1\r\nOK",
	}, nil)
	s := &service{cfg: defaultConfig(), log: quietLog(), link: m.link, modem: m,
		state: newStateWriter(filepath.Join(t.TempDir(), "state.json"), quietLog()), net: &netSwitch{}}
	s.prepareVoice = func() error { return nil }
	line, _, _, _ := newTestLine(t, 16000)
	return s, line
}

func TestBuiltinSession(t *testing.T) {
	// External mode: not this line's modem mode, and nothing to restart.
	s, line := builtinService(t, "2,0")
	s.sleep = func(c context.Context, d time.Duration) error { return c.Err() }
	if reason, err := s.builtinUp(line)(context.Background(), newRegTracker()); reason != endNotExternal || err == nil {
		t.Errorf("external mode: %s, %v", reason, err)
	}

	// Registered: the session stands until the service stops.
	s, line = builtinService(t, "1,1")
	ctx, cancel := context.WithCancel(context.Background())
	waits := 0
	s.sleep = func(c context.Context, d time.Duration) error {
		if waits++; waits == 7 {
			cancel()
		}
		return c.Err()
	}
	tr := newRegTracker()
	reason, err := s.builtinUp(line)(ctx, tr)
	if reason != endStop || !errors.Is(err, context.Canceled) || !tr.stood() {
		t.Errorf("registered: %s, %v, stood %v", reason, err, tr.stood())
	}

	// A buffer the modem kept ends the session without a radio restart.
	s, line = builtinService(t, "1,1")
	s.sleep = func(c context.Context, d time.Duration) error { return c.Err() }
	line.dirty = true
	if reason, _ := s.builtinUp(line)(context.Background(), newRegTracker()); reason != endHelper {
		t.Errorf("dirty line: %s", reason)
	}

	// The router cannot carry calls through the DSP: nothing for the radio to fix.
	s, line = builtinService(t, "1,1")
	s.sleep = func(c context.Context, d time.Duration) error { return c.Err() }
	s.prepareVoice = func() error { return errors.New("no module") }
	if reason, _ := s.builtinUp(line)(context.Background(), newRegTracker()); reason != endHelper {
		t.Errorf("no module: %s", reason)
	}
}
