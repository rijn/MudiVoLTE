package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setup must learn that voice=builtin cannot run here before it changes the
// modem and restarts the router: a module for another kernel, an unknown
// modem firmware, a package without the builtin parts.
func TestBuiltinCheck(t *testing.T) {
	if _, err := os.Stat(voiceMemNode); err == nil {
		t.Skip("the module is loaded on this machine")
	}
	dir := t.TempDir()
	helper := filepath.Join(dir, "mudi-diag-helper")
	os.WriteFile(helper, []byte("x"), 0o755)
	ko := func(kernel string) string {
		p := filepath.Join(dir, kernel+".ko")
		os.WriteFile(p, []byte("\x7fELF....license=GPL\x00vermagic="+kernel+" SMP preempt mod_unload aarch64\x00name=mudi_voicemem\x00"), 0o644)
		return p
	}
	oldClock, oldProfile := builtinClock, builtinProfile
	t.Cleanup(func() { builtinClock, builtinProfile = oldClock, oldProfile })
	builtinClock = func() uint64 { return 1 }
	builtinProfile = func() error { return nil }

	run := kernelRelease()
	if run == "" {
		t.Skip("no uname")
	}
	if err := builtinCheck(ko(run), helper, false); err != nil {
		t.Fatalf("module for the running kernel refused: %v", err)
	}
	err := builtinCheck(ko("9.9.9-other"), helper, false)
	if err == nil || !strings.Contains(err.Error(), "built for kernel 9.9.9-other") || !strings.Contains(err.Error(), run) {
		t.Fatalf("module for another kernel: %v", err)
	}
	if err := builtinCheck(filepath.Join(dir, "none.ko"), helper, false); err == nil || !strings.Contains(err.Error(), "built without voice=builtin") {
		t.Fatalf("no module: %v", err)
	}
	if err := builtinCheck(ko(run), filepath.Join(dir, "none"), false); err == nil || !strings.Contains(err.Error(), "built without voice=builtin") {
		t.Fatalf("no DIAG helper: %v", err)
	}
	builtinProfile = func() error { return errors.New("modem firmware with catalogue 0123456789ab… is not known") }
	if err := builtinCheck(ko(run), helper, false); err == nil || !strings.Contains(err.Error(), "not known") {
		t.Fatalf("unknown modem firmware: %v", err)
	}
	builtinProfile = func() error { return nil }
	builtinClock = func() uint64 { return 0 }
	if err := builtinCheck(ko(run), helper, false); err == nil {
		t.Fatal("no CPU counter accepted")
	}
}

func TestModuleKernel(t *testing.T) {
	for in, want := range map[string]string{
		"a\x00vermagic=5.15.170-perf SMP preempt mod_unload aarch64\x00b": "5.15.170-perf",
		"vermagic=6.1.0\x00": "6.1.0",
		"no magic here":      "",
	} {
		if got := moduleKernel([]byte(in)); got != want {
			t.Errorf("moduleKernel(%q) = %q, want %q", in, got, want)
		}
	}
}
