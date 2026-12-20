package main

// Service session in "built-in" voice mode: the modem registers with IMS by
// itself, so a session is the wait for that registration and then watching
// the modem's calls (modemline.go) for as long as it stands.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"syscall"
	"time"

	"github.com/xarvel/MudiVoLTE/src/imsd/dspvoice"
	"github.com/xarvel/MudiVoLTE/volte/reg"
)

const (
	voiceBuiltin = "builtin"
	voiceMemNode = "/dev/mudi-voicemem"
)

func (c *Config) diagHelper() string {
	if c.DiagHelper != "" {
		return c.DiagHelper
	}
	return "/usr/sbin/mudi-diag-helper"
}

func (c *Config) voiceModule() string {
	if c.VoiceModule != "" {
		return c.VoiceModule
	}
	return "/usr/lib/mudi-volte/mudi_voicemem.ko"
}

var qcfgIMS = regexp.MustCompile(`\+QCFG:\s*"ims",\s*(\d),\s*(\d)`)

// modemIMS reads the modem's IMS mode and whether it has a VoLTE
// registration.
func (s *service) modemIMS(ctx context.Context) (mode int, registered bool, err error) {
	out, err := s.link.query(ctx, `AT+QCFG="ims"`)
	if err != nil {
		return 0, false, err
	}
	m := qcfgIMS.FindStringSubmatch(out)
	if m == nil {
		return 0, false, fmt.Errorf("QCFG ims: cannot read the reply %.80q", out)
	}
	return int(m[1][0] - '0'), m[2] == "1", nil
}

// newModemLine builds the line of this router: the real modem, DSP and helper.
func newModemLine(s *service) *modemLine {
	vsid := uint32(dspvoice.VSIDSim1)
	logf := func(format string, args ...any) { s.log.Info("dsp: " + fmt.Sprintf(format, args...)) }
	l := &modemLine{at: ubusAT(10 * time.Second), log: s.log, poll: 500 * time.Millisecond}
	l.openGraph = func() (voiceGraph, error) {
		// A buffer the DSP kept from an earlier graph: a new graph on the
		// same call would merge into the modem's own session (PROTOCOLS §4.6).
		if voiceMemStranded() {
			return nil, fmt.Errorf("the module holds a buffer of an earlier call: %w", dspvoice.ErrDirty)
		}
		g, err := dspvoice.OpenGraph(vsid, logf)
		if err != nil {
			return nil, err
		}
		return g, nil
	}
	l.startDiag = func() (voiceDiag, error) {
		p, err := dspvoice.ProfileFor(dspvoice.Catalogue)
		if err != nil {
			return nil, err
		}
		d, err := dspvoice.StartDiag(s.cfg.diagHelper(), p, vsid, logf)
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	l.onEvent = func(imsCall, CallState) {}
	l.onIncoming = func(c imsCall, _ string) { go c.Reject(context.Background(), rejectDecline, "Decline") }
	if s.mgr != nil {
		l.onEvent = s.mgr.onIMSEvent
		l.onIncoming = s.mgr.incomingFromNetwork
	}
	return l
}

// builtinPrepare checks what calls through the DSP need on this router.
// Replaced in tests.
func (s *service) builtinPrepare() error {
	if err := builtinCheck(s.cfg.voiceModule(), s.cfg.diagHelper(), true); err != nil {
		return err
	}
	if voiceMemStranded() {
		return errors.New("the modem still holds an audio buffer of an earlier call: restart the router")
	}
	return nil
}

// builtinCheck tells whether voice=builtin can work on this router: the CPU
// counter, a known modem firmware, the DIAG helper and a kernel module built
// for the running kernel. load also loads the module when it is not loaded
// yet; `mudi-volte setup` runs this before it changes anything in the modem.
func builtinCheck(module, diagHelper string, load bool) error {
	if builtinClock() == 0 {
		return errors.New("the CPU counter cannot be read")
	}
	if err := builtinProfile(); err != nil {
		return fmt.Errorf("%w: voice=builtin knows only the modem firmware it was tested with", err)
	}
	if _, err := os.Stat(diagHelper); err != nil {
		return fmt.Errorf("no %s: this package was built without voice=builtin", diagHelper)
	}
	if _, err := os.Stat(voiceMemNode); err == nil {
		return nil // loaded
	}
	ko, err := os.ReadFile(module)
	if err != nil {
		return fmt.Errorf("no kernel module %s: this package was built without voice=builtin", module)
	}
	if want, have := moduleKernel(ko), kernelRelease(); want != "" && have != "" && want != have {
		return fmt.Errorf("the kernel module %s is built for kernel %s, this router runs %s (another GL firmware): voice=builtin needs the module built for this kernel", module, want, have)
	}
	if !load {
		return nil
	}
	if out, err := exec.Command("insmod", module).CombinedOutput(); err != nil {
		return fmt.Errorf("kernel module %s: %v: %s", module, err, out)
	}
	return nil
}

// Replaced in tests.
var (
	builtinClock   = dspvoice.ClockUs
	builtinProfile = func() error {
		_, err := dspvoice.ProfileFor(dspvoice.Catalogue)
		return err
	}
)

// moduleKernel returns the kernel release a module was built for: the first
// word of its vermagic ("5.15.170-perf SMP preempt mod_unload aarch64").
func moduleKernel(ko []byte) string {
	i := bytes.Index(ko, []byte("vermagic="))
	if i < 0 {
		return ""
	}
	v := ko[i+len("vermagic="):]
	if j := bytes.IndexAny(v, " \x00"); j >= 0 {
		v = v[:j]
	}
	return string(v)
}

// kernelRelease is uname -r.
func kernelRelease() string {
	var u syscall.Utsname
	if syscall.Uname(&u) != nil {
		return ""
	}
	var b []byte
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}

// imsSMS sets the modem's SMS over IMS as ims_sms says (AT+CASIMS, TS
// 27.007 §10.1.53). With it on, the modem's IMS client sends every SMS over
// IMS, and a network without SMS over IMS refuses them all (+CMS ERROR: 350);
// off, they go over SGs as with External VoLTE Stack. Set on every start:
// the value does not outlive a restart of the modem.
func (s *service) imsSMS(ctx context.Context) {
	want := "0"
	if s.cfg.IMSSMS {
		want = "1"
	}
	if _, err := s.link.command(ctx, "AT+CASIMS="+want); err != nil {
		s.log.Warn("modem: SMS over IMS not set; outgoing SMS may fail", "casims", want, "err", err)
		return
	}
	s.log.Info("modem: SMS over IMS set", "casims", want)
}

// voiceMemStranded tells whether the kernel module keeps a buffer the DSP
// did not give back.
func voiceMemStranded() bool {
	b, err := os.ReadFile("/sys/module/mudi_voicemem/parameters/stranded")
	return err == nil && len(b) > 0 && b[0] != '0'
}

func (s *service) builtinUp(line *modemLine) func(ctx context.Context, tr *regTracker) (string, error) {
	return func(ctx context.Context, tr *regTracker) (string, error) {
		s.state.update(func(st *serviceState) {
			st.Phase, st.Registered = "modem", false
			st.Interface, st.Address, st.PCSCF = "", "", nil
		})
		mode, _, err := s.modemIMS(ctx)
		if err != nil {
			return endSetup, fmt.Errorf("modem: %w", err)
		}
		if mode == 2 {
			return endNotExternal, errors.New("the modem is in External VoLTE mode, this line needs the modem's own (run: mudi-volte modem builtin)")
		}
		prepare := s.prepareVoice
		if prepare == nil {
			prepare = s.builtinPrepare
		}
		if err := prepare(); err != nil {
			return endHelper, err
		}
		if off, err := s.modem.radioOff(ctx); err == nil && off {
			return endRadioOff, errors.New("the radio is off (airplane mode)")
		}
		s.state.update(func(st *serviceState) { st.Phase = "registering" })
		for deadline := time.Now().Add(3 * time.Minute); ; {
			if _, registered, err := s.modemIMS(ctx); err == nil && registered {
				break
			}
			if time.Now().After(deadline) {
				return endReg, errors.New("the modem did not register with IMS within 3 minutes")
			}
			if err := s.sleep(ctx, 5*time.Second); err != nil {
				return endStop, err
			}
		}
		s.imsSMS(ctx)
		tr.set(reg.StatusRegistered)
		s.log.Info("service: the modem is registered with IMS; calls go through its own voice stack")
		s.state.update(func(st *serviceState) { st.Phase, st.Registered = "registered", true })

		wctx, cancel := context.WithCancel(ctx)
		defer cancel()
		// Dialling is open only while the watch runs: nobody else would see
		// a dialled call listed or ended.
		line.setUp(true)
		defer line.setUp(false)
		go line.watch(wctx)
		if s.mgr != nil {
			defer s.mgr.networkDown()
		}
		lost := 0
		for n := 1; ; n++ {
			if err := s.sleep(ctx, 10*time.Second); err != nil {
				return endStop, err
			}
			s.state.update(nil) // the list of phones in the state file
			line.mu.Lock()
			dirty, busy := line.dirty, line.cur != nil
			line.mu.Unlock()
			if dirty {
				return endHelper, errors.New("the modem kept an audio buffer after a call: restart the router")
			}
			if busy || n%3 != 0 {
				continue // every 30 s, and never during a call
			}
			if off, err := s.modem.radioOff(ctx); err == nil && off {
				return endRadioOff, errors.New("the radio is off (airplane mode)")
			}
			_, registered, err := s.modemIMS(ctx)
			switch {
			case err != nil:
			case registered:
				lost = 0
			default:
				if lost++; lost >= 4 {
					return endReg, errors.New("the modem lost its IMS registration")
				}
			}
		}
	}
}

// lineDialer lets the call manager be built before the line is.
type lineDialer struct{ line *modemLine }

func (d *lineDialer) Dial(ctx context.Context, to string) (imsCall, error) {
	if d.line == nil {
		return nil, &dialError{Code: 503, Reason: "Service Unavailable"}
	}
	return d.line.Dial(ctx, to)
}
