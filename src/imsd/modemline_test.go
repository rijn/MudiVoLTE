package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xarvel/MudiVoLTE/src/imsd/dspvoice"
)

// callModem answers AT commands from a call list the test edits.
type callModem struct {
	mu    sync.Mutex
	rows  []string // voice rows of +CLCC
	log   []string // commands other than +CLCC, and graph/diag steps
	onATA func()
	onATD func()
	onATH func()
}

func (f *callModem) note(s string) {
	f.mu.Lock()
	f.log = append(f.log, s)
	f.mu.Unlock()
}

func (f *callModem) set(rows ...string) {
	f.mu.Lock()
	f.rows = rows
	f.mu.Unlock()
}

func (f *callModem) steps() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, " ")
}

func (f *callModem) at(_ context.Context, cmd string) (string, error) {
	if cmd == "AT+CLCC" {
		f.mu.Lock()
		defer f.mu.Unlock()
		// the data-mode rows the real modem always lists
		return "\r\n+CLCC: 1,1,0,1,0,\"\",128\r\n" + strings.Join(f.rows, "") + "\r\nOK\r\n", nil
	}
	f.note(cmd)
	var hook func()
	switch {
	case cmd == "ATA":
		hook = f.onATA
	case cmd == "ATH":
		hook = f.onATH
	case strings.HasPrefix(cmd, "ATD"):
		hook = f.onATD
	}
	if hook != nil {
		hook()
	}
	return "\r\nOK\r\n", nil
}

type fakeGraph struct {
	f        *callModem
	closeErr error
	rate     int
}

func (g *fakeGraph) Start(rate int) error { g.rate = rate; g.f.note("start"); return nil }
func (g *fakeGraph) Close() error         { g.f.note("close"); return g.closeErr }
func (g *fakeGraph) Run(ctx context.Context, rate int, _ uint32, next func([]byte), sink func([]byte)) (dspvoice.Stats, error) {
	g.f.note("run")
	frame := make([]byte, rate/50*2)
	for ctx.Err() == nil {
		next(frame)
		sink(frame)
		time.Sleep(time.Millisecond)
	}
	return dspvoice.Stats{}, nil
}

type fakeDiag struct {
	f    *callModem
	rate int
}

func (d *fakeDiag) Settle(context.Context) (int, uint32, error) {
	d.f.note("settle")
	return d.rate, 1, nil
}
func (d *fakeDiag) Codec() string { return "AMR-WB" }
func (d *fakeDiag) Stop()         { d.f.note("diag-stop") }

type lineEvents struct {
	mu       sync.Mutex
	incoming chan imsCall
	from     string
	states   []CallState
}

func (e *lineEvents) got(s CallState) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, x := range e.states {
		if x == s {
			return true
		}
	}
	return false
}

func newTestLine(t *testing.T, rate int) (*modemLine, *callModem, *fakeGraph, *lineEvents) {
	t.Helper()
	f := &callModem{}
	g := &fakeGraph{f: f}
	ev := &lineEvents{incoming: make(chan imsCall, 1)}
	l := &modemLine{at: f.at, log: slog.New(slog.NewTextHandler(io.Discard, nil)), poll: 2 * time.Millisecond, up: true,
		openGraph: func() (voiceGraph, error) { f.note("open"); return g, nil },
		startDiag: func() (voiceDiag, error) { f.note("diag"); return &fakeDiag{f: f, rate: rate}, nil },
		onIncoming: func(c imsCall, from string) {
			ev.mu.Lock()
			ev.from = from
			ev.mu.Unlock()
			ev.incoming <- c
		},
		onEvent: func(_ imsCall, s CallState) {
			ev.mu.Lock()
			ev.states = append(ev.states, s)
			ev.mu.Unlock()
		}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go l.watch(ctx)
	return l, f, g, ev
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

const (
	rowIncoming = "+CLCC: 4,1,4,0,0,\"+995599000000\",145\r\n"
	rowTalking  = "+CLCC: 4,1,0,0,0,\"+995599000000\",145\r\n"
	rowDialing  = "+CLCC: 4,0,2,0,0,\"0611234567\",129\r\n"
	rowAlerting = "+CLCC: 4,0,3,0,0,\"0611234567\",129\r\n"
	rowAnswered = "+CLCC: 4,0,0,0,0,\"0611234567\",129\r\n"
)

func TestModemLineIncoming(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	f.onATA = func() { f.set(rowTalking) }
	f.set(rowIncoming)
	var call imsCall
	select {
	case call = <-ev.incoming:
	case <-time.After(3 * time.Second):
		t.Fatal("the incoming call was not reported")
	}
	if ev.from != "+995599000000" || call.Direction() != CallIncoming {
		t.Errorf("from %q, direction %s", ev.from, call.Direction())
	}
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The graph must be open before the modem answers, and started only
	// once the codec is known.
	if got := f.steps(); got != "diag open ATA settle start" {
		t.Errorf("answer went: %s", got)
	}
	leg, err := networkLeg(call, l.log)
	if err != nil {
		t.Fatal(err)
	}
	frames := make(chan int, 1000)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go leg.Run(ctx, func(pcm []int16) {
		select {
		case frames <- len(pcm):
		default:
		}
	})
	if n := <-frames; n != 320 {
		t.Errorf("a frame of %d samples reached the bridge, want 320", n)
	}
	if err := leg.WriteFrame(ctx, make([]int16, 320)); err != nil {
		t.Error(err)
	}

	f.set() // the caller hangs up
	eventually(t, "the end of the call", func() bool { return ev.got(CallStateEnded) })
	eventually(t, "the graph closed", func() bool { return strings.HasSuffix(f.steps(), "close diag-stop") })
	if strings.Contains(f.steps(), "ATH") {
		t.Error("a call the caller ended was hung up again")
	}
	eventually(t, "the line free", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.cur == nil })
}

func TestModemLineNarrowband(t *testing.T) {
	l, f, g, ev := newTestLine(t, 8000)
	f.onATA = func() { f.set(rowTalking) }
	f.onATH = func() { f.set() }
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if g.rate != 8000 {
		t.Errorf("graph started at %d Hz", g.rate)
	}
	leg, _ := networkLeg(call, l.log)
	frames := make(chan int, 1000)
	go leg.Run(context.Background(), func(pcm []int16) {
		select {
		case frames <- len(pcm):
		default:
		}
	})
	if n := <-frames; n != 320 {
		t.Errorf("an 8 kHz frame reached the bridge as %d samples, want 320", n)
	}
	if err := call.Hangup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f.steps(), "ATH close diag-stop") {
		t.Errorf("hangup went: %s", f.steps())
	}
}

func TestModemLineOutgoing(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	f.onATD = func() {
		f.set(rowDialing)
		go func() {
			time.Sleep(20 * time.Millisecond)
			f.set(rowAlerting)
			time.Sleep(20 * time.Millisecond)
			f.set(rowAnswered)
		}()
	}
	call, err := l.Dial(context.Background(), "0611234567")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.steps(); got != "diag open ATD0611234567; settle start" {
		t.Errorf("dial went: %s", got)
	}
	for _, s := range []CallState{CallStateDialing, CallStateRinging, CallStateActive} {
		if !ev.got(s) {
			t.Errorf("no %s event", s)
		}
	}
	if _, err := l.Dial(context.Background(), "0611234567"); err == nil {
		t.Error("a second call was placed on a busy line")
	}
	f.onATH = func() { f.set() }
	if err := call.Hangup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f.steps(), "ATH close diag-stop") {
		t.Errorf("hangup went: %s", f.steps())
	}
}

func TestModemLineDialRefusedAndCancelled(t *testing.T) {
	l, f, _, _ := newTestLine(t, 16000)
	f.onATD = func() {
		f.set(rowDialing)
		go func() { time.Sleep(20 * time.Millisecond); f.set() }() // the network refuses
	}
	_, err := l.Dial(context.Background(), "0611234567")
	var de *dialError
	if !errors.As(err, &de) || de.Code != 480 {
		t.Fatalf("a refused call ended with %v", err)
	}
	// Released, and hung up all the same in case the modem still had it.
	eventually(t, "the graph closed", func() bool {
		st := f.steps()
		return strings.Contains(st, "close diag-stop") && strings.Count(st, "ATH") == 1
	})

	f.mu.Lock()
	f.log = nil
	f.mu.Unlock()
	f.onATD = func() { f.set(rowDialing) }
	f.onATH = func() { f.set() }
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := l.Dial(ctx, "0611234567"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a cancelled dial ended with %v", err)
	}
	if got := f.steps(); got != "diag open ATD0611234567; ATH close diag-stop" {
		t.Errorf("cancel went: %s", got)
	}
	if _, err := l.Dial(context.Background(), "112; AT+CFUN=0"); err == nil {
		t.Error("a number with a command in it was dialled")
	}
}

func TestModemLineStopsAfterDirtyClose(t *testing.T) {
	l, f, g, ev := newTestLine(t, 16000)
	g.closeErr = dspvoice.ErrDirty
	f.onATA = func() { f.set(rowTalking) }
	f.onATH = func() { f.set() }
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	call.Hangup(context.Background())
	_, err := l.Dial(context.Background(), "0611234567")
	var de *dialError
	if !errors.As(err, &de) || de.Code != 503 {
		t.Errorf("after an unconfirmed cleanup a dial ended with %v", err)
	}
}

// Opening the graph takes about a second on the router, and the modem lists
// an outgoing call only some time after ATD: the empty list meanwhile is no
// end of the call (live 20.12: the daemon gave up before ATD and left the
// modem ringing the far end).
func TestModemLineDialSlowSetup(t *testing.T) {
	l, f, g, ev := newTestLine(t, 16000)
	l.openGraph = func() (voiceGraph, error) {
		time.Sleep(40 * time.Millisecond) // twenty polls of an empty list
		f.note("open")
		return g, nil
	}
	f.onATD = func() {
		go func() {
			time.Sleep(40 * time.Millisecond) // not listed yet
			f.set(rowDialing)
			time.Sleep(20 * time.Millisecond)
			f.set(rowAlerting)
			time.Sleep(20 * time.Millisecond)
			f.set(rowAnswered)
		}()
	}
	call, err := l.Dial(context.Background(), "0611234567")
	if err != nil {
		t.Fatalf("dial: %v (steps: %s)", err, f.steps())
	}
	if got := f.steps(); got != "diag open ATD0611234567; settle start" {
		t.Errorf("dial went: %s", got)
	}
	if !ev.got(CallStateActive) {
		t.Error("no active event")
	}
	f.onATH = func() { f.set() }
	call.Hangup(context.Background())
}

// A modem that takes ATD but never lists the call: the dial gives up and
// hangs up, it does not wait for ever.
func TestModemLineDialNeverListed(t *testing.T) {
	old := dialListWait
	dialListWait = 50 * time.Millisecond
	defer func() { dialListWait = old }()
	l, f, _, _ := newTestLine(t, 16000)
	_, err := l.Dial(context.Background(), "0611234567")
	var de *dialError
	if !errors.As(err, &de) || de.Code != 503 {
		t.Fatalf("dial ended with %v", err)
	}
	if got := f.steps(); got != "diag open ATD0611234567; ATH close diag-stop" {
		t.Errorf("steps: %s", got)
	}
}

// The caller hangs up while the graph is being opened for the answer: the
// graph and the helper must still be released.
func TestModemLineCallerLeavesDuringAnswer(t *testing.T) {
	l, f, g, ev := newTestLine(t, 16000)
	opened := make(chan struct{})
	l.openGraph = func() (voiceGraph, error) {
		f.set() // the caller hangs up now
		eventually(t, "the end seen", func() bool { return ev.got(CallStateEnded) })
		f.note("open")
		close(opened)
		return g, nil
	}
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err == nil {
		t.Error("answering a call that is gone succeeded")
	}
	<-opened
	eventually(t, "graph and helper released", func() bool { return strings.HasSuffix(f.steps(), "open close diag-stop") })
	if strings.Contains(f.steps(), "ATA") {
		t.Errorf("a call that was gone was answered: %s", f.steps())
	}
	eventually(t, "the line free", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.cur == nil })
}
