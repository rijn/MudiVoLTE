//go:build linux

package dspvoice

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A Graph after Close has no channel and no buffer: Start and Run on it
// fail, they must not crash the daemon.
func TestGraphUseAfterClose(t *testing.T) {
	ids, err := NewIDs(ownedLow | 0x100 | 1)
	if err != nil {
		t.Fatal(err)
	}
	g := &Graph{ids: ids} // what Close leaves behind
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	uses := []struct {
		name string
		use  func() error
	}{
		{"Start", func() error { return g.Start(16000) }},
		{"Run", func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			_, err := g.Run(ctx, 16000, 1, func([]byte) {}, func([]byte) {})
			return err
		}},
	}
	for _, u := range uses {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s on a closed graph panics: %v", u.name, r)
				}
			}()
			if err := u.use(); err == nil {
				t.Errorf("%s on a closed graph succeeded", u.name)
			}
		}()
	}
}

// A failed open whose cleanup the DSP did not confirm reports ErrDirty so
// that the line stops taking calls.
func TestFailedOpenKeepsErrDirty(t *testing.T) {
	open := errors.New("no reply from 0x1 within 2s")
	err := withCleanup(open, ErrDirty)
	if !errors.Is(err, ErrDirty) || !errors.Is(err, open) {
		t.Errorf("%v: ErrDirty %v, the open's error %v", err, errors.Is(err, ErrDirty), errors.Is(err, open))
	}
	if withCleanup(open, nil) != open {
		t.Error("a clean cleanup changed the error")
	}
}
