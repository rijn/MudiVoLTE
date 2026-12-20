package main

// The line on the modem's own voice stack when calls end, overlap or fail
// at awkward moments: the end of a call racing the start of its audio, a
// second caller (call waiting), a dial given up on while the graph opens,
// a dial between sessions, a DSP that kept a buffer, a hangup the modem
// did not take.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xarvel/MudiVoLTE/src/imsd/dspvoice"
)

// lifeGraph keeps the rules of dspvoice.Graph and records every breach: the
// real Graph is not safe for concurrent use (one rpmsg fd, the channel's
// maps), and after Close it has no channel and no buffer.
type lifeGraph struct {
	f         *callModem
	startHook func()

	mu     sync.Mutex
	busy   int // Start or Run in progress
	closed bool
	broken []string
}

func (g *lifeGraph) enter(what string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		g.broken = append(g.broken, what+" after Close")
	}
	g.busy++
}

func (g *lifeGraph) leave() {
	g.mu.Lock()
	g.busy--
	g.mu.Unlock()
}

func (g *lifeGraph) breaches() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.broken...)
}

func (g *lifeGraph) Start(rate int) error {
	g.enter("Start")
	defer g.leave()
	g.f.note("start")
	if g.startHook != nil {
		g.startHook()
	}
	return nil
}

func (g *lifeGraph) Run(ctx context.Context, rate int, _ uint32, next func([]byte), sink func([]byte)) (dspvoice.Stats, error) {
	g.enter("Run")
	defer g.leave()
	g.f.note("run")
	frame := make([]byte, rate/50*2)
	for ctx.Err() == nil {
		next(frame)
		sink(frame)
		time.Sleep(time.Millisecond)
	}
	return dspvoice.Stats{}, nil
}

func (g *lifeGraph) Close() error {
	g.mu.Lock()
	if g.busy > 0 {
		g.broken = append(g.broken, "Close while Start or Run runs")
	}
	g.closed = true
	g.mu.Unlock()
	g.f.note("close")
	return nil
}

// The caller hangs up while the DSP takes the START of the graph (four
// round trips on the router): the graph is closed only after Start, and the
// answer reports the call as gone.
func TestModemLineCallerLeavesWhileGraphStarts(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	g := &lifeGraph{f: f}
	l.openGraph = func() (voiceGraph, error) { f.note("open"); return g, nil }
	f.onATA = func() { f.set(rowTalking) }
	g.startHook = func() {
		f.set() // the caller hangs up now
		eventually(t, "the end seen", func() bool { return ev.got(CallStateEnded) })
		time.Sleep(20 * time.Millisecond) // finish has had its chance to close the graph
	}
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err == nil {
		t.Errorf("Answer reported a call that had ended as connected (steps: %s)", f.steps())
		if leg, err := networkLeg(call, l.log); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			_ = leg.Run(ctx, func([]int16) {})
			cancel()
		}
	}
	eventually(t, "the graph closed", func() bool { return strings.Contains(f.steps(), "close") })
	if b := g.breaches(); len(b) > 0 {
		t.Errorf("the voice graph was used against its rules: %s (steps: %s)", strings.Join(b, "; "), f.steps())
	}
}

// The caller hangs up after the answer and before the bridge asks for the
// audio leg: the bridge gets no leg on the closed graph.
func TestModemLineNoLegForAnEndedCall(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	g := &lifeGraph{f: f}
	l.openGraph = func() (voiceGraph, error) { f.note("open"); return g, nil }
	f.onATA = func() { f.set(rowTalking) }
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.set() // the caller hangs up right after the answer
	eventually(t, "the graph closed by the watcher", func() bool { return strings.Contains(f.steps(), "close") })
	if leg, err := networkLeg(call, l.log); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		_ = leg.Run(ctx, func([]int16) {})
		cancel()
		t.Errorf("an ended call gave the bridge an audio leg (steps: %s)", f.steps())
	}
	if b := g.breaches(); len(b) > 0 {
		t.Errorf("the voice graph was used against its rules: %s", strings.Join(b, "; "))
	}
}

// A leg made just before the end of the call, run after it: Run must not
// touch the closed graph.
func TestModemLineLegRunAfterTheEnd(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	g := &lifeGraph{f: f}
	l.openGraph = func() (voiceGraph, error) { f.note("open"); return g, nil }
	f.onATA = func() { f.set(rowTalking) }
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	leg, err := networkLeg(call, l.log)
	if err != nil {
		t.Fatal(err)
	}
	f.set()
	eventually(t, "the graph closed", func() bool { return strings.Contains(f.steps(), "close") })
	if err := leg.Run(context.Background(), func([]int16) {}); err == nil {
		t.Error("the stream of an ended call ran")
	}
	if b := g.breaches(); len(b) > 0 {
		t.Errorf("the voice graph was used against its rules: %s", strings.Join(b, "; "))
	}
}

const (
	rowTalking1  = "+CLCC: 1,1,0,0,0,\"+995599000000\",145\r\n"
	rowWaiting2  = "+CLCC: 2,1,5,0,0,\"+447700900111\",145\r\n" // a second caller, call waiting
	rowIncoming2 = "+CLCC: 2,1,4,0,0,\"+447700900111\",145\r\n" // the same, once alone
)

// A second caller during a call (call waiting keeps the list non-empty):
// the line still sees the end of its own call, offers the second one to
// the call manager at once (which turns it away: busy), and releases only
// that one by its index.
func TestModemLineWaitingCall(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	f.onATA = func() { f.set(rowTalking) }
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.set(rowTalking, rowWaiting2)
	var second imsCall
	select {
	case second = <-ev.incoming:
	case <-time.After(3 * time.Second):
		t.Fatal("the second caller never reached the call manager")
	}
	if ev.got(CallStateEnded) {
		t.Fatal("the second caller ended the first call")
	}
	if err := second.Answer(context.Background()); err == nil {
		t.Error("the second call was answered over the first")
	}
	if got := f.steps(); !strings.HasSuffix(got, "AT+CHLD=12") || strings.Contains(got, "ATH") {
		t.Errorf("turning the second call away went: %s", got)
	}

	// The first caller hangs up while the second still rings.
	f.set(rowIncoming2)
	eventually(t, "the end of the first call", func() bool { return ev.got(CallStateEnded) })
	eventually(t, "the line free", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.cur == nil })
	// The second call was turned away, and the modem still has it: with
	// the line free it goes with ATH.
	f.onATH = func() { f.set() }
	eventually(t, "the turned-away call hung up", func() bool { return strings.HasSuffix(f.steps(), "ATH") })
	if err := call.Hangup(context.Background()); err != nil {
		t.Errorf("hanging up an ended call: %v", err)
	}
}

// With a second call listed, the user's hangup ends only the line's call.
func TestModemLineHangupWithAWaitingCall(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	f.onATA = func() { f.set(rowTalking1) }
	f.set("+CLCC: 1,1,4,0,0,\"+995599000000\",145\r\n")
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.onIncoming = func(imsCall, string) {} // the manager has not turned it away yet
	f.set(rowTalking1, rowWaiting2)
	eventually(t, "the second call seen", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.extra) == 1 })
	if err := call.Hangup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.steps(); !strings.HasSuffix(got, "AT+CHLD=11 close diag-stop") {
		t.Errorf("hangup went: %s", got)
	}
}

// Between sessions (the modem registering, the pause before the next
// session) no watch follows the modem: a dial would ring the far end for
// dialListWait and then be cut. It gets 503 at once instead.
func TestBuiltinDialWhileTheSessionIsDown(t *testing.T) {
	old := dialListWait
	dialListWait = 100 * time.Millisecond
	defer func() { dialListWait = old }()

	m := fakeModem(map[string]string{
		`AT+QCFG="ims"`: "+QCFG: \"ims\",1,0\r\nOK", // built-in mode, not registered yet
		"AT+CFUN?":      "+CFUN: 1\r\nOK",
	}, nil)
	s := &service{cfg: defaultConfig(), log: quietLog(), link: m.link, modem: m,
		state: newStateWriter(t.TempDir()+"/state.json", quietLog()), net: &netSwitch{}}
	s.prepareVoice = func() error { return nil }
	registering := make(chan struct{}, 1)
	s.sleep = func(c context.Context, d time.Duration) error {
		select {
		case registering <- struct{}{}:
		default:
		}
		<-c.Done()
		return c.Err()
	}
	f := &callModem{}
	g := &fakeGraph{f: f}
	f.onATD = func() { f.set(rowDialing) }
	f.onATH = func() { f.set() }
	line := &modemLine{at: f.at, log: slog.New(slog.NewTextHandler(io.Discard, nil)), poll: 2 * time.Millisecond,
		openGraph:  func() (voiceGraph, error) { f.note("open"); return g, nil },
		startDiag:  func() (voiceDiag, error) { f.note("diag"); return &fakeDiag{f: f, rate: 16000}, nil },
		onIncoming: func(imsCall, string) {}, onEvent: func(imsCall, CallState) {}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.builtinUp(line)(ctx, newRegTracker())
	<-registering

	_, err := (&lineDialer{line: line}).Dial(context.Background(), "0611234567")
	var de *dialError
	if !errors.As(err, &de) || de.Code != 503 {
		t.Errorf("dial while the session is down: %v", err)
	}
	if f.steps() != "" {
		t.Errorf("the modem was used while no watch follows it: %s", f.steps())
	}
}

// The phone gives up while the graph opens for a dial: the call manager
// hangs the call up (ATH, nothing listed yet) and then cancels the dial.
// No ATD may follow; and if it went out already, an ATH follows it.
func TestModemLineDialCancelledWhileTheGraphOpens(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("atd-in-flight=%v", late), func(t *testing.T) {
			l, f, _, _ := newTestLine(t, 16000)
			var serial sync.Mutex // the GL proxy runs one command at a time, in order
			l.at = func(ctx context.Context, cmd string) (string, error) {
				if cmd != "AT+CLCC" {
					serial.Lock()
					defer serial.Unlock()
				}
				reply, err := f.at(ctx, cmd)
				if ctx.Err() != nil {
					return "", ctx.Err() // ubus killed; the modem got the line
				}
				return reply, err
			}
			var mu sync.Mutex
			var dialing imsCall
			l.onEvent = func(c imsCall, s CallState) {
				if s == CallStateDialing {
					mu.Lock()
					dialing = c
					mu.Unlock()
				}
			}
			dialCtx, dialCancel := context.WithCancel(context.Background())
			defer dialCancel()
			athRunning := make(chan struct{})
			var once sync.Once
			f.onATH = func() {
				once.Do(func() { close(athRunning) })
				time.Sleep(30 * time.Millisecond) // the ubus round trip
				f.set()
			}
			f.onATD = func() {
				f.set(rowDialing)
				time.Sleep(30 * time.Millisecond)
			}
			g := &fakeGraph{f: f}
			l.openGraph = func() (voiceGraph, error) {
				mu.Lock()
				c := dialing
				mu.Unlock()
				go func() { // cancelDial: hangupNet, then the dial's cancel
					_ = c.Hangup(context.Background())
					dialCancel()
				}()
				<-athRunning
				if late {
					// The graph is ready before finish runs: Dial passes
					// its check and sends ATD behind the ATH.
					f.note("open")
					return g, nil
				}
				eventually(t, "the hangup done", func() bool { return c.(*modemCall).ctx.Err() != nil })
				f.note("open")
				return g, nil
			}
			if _, err := l.Dial(dialCtx, "0611234567"); err == nil {
				t.Fatal("a cancelled dial succeeded")
			}
			eventually(t, "nothing left on the modem", func() bool {
				f.mu.Lock()
				defer f.mu.Unlock()
				return len(f.rows) == 0
			})
			st := f.steps()
			if i := strings.LastIndex(st, "ATD"); i >= 0 && !strings.Contains(st[i:], "ATH") {
				t.Errorf("ATD went out after the last ATH: %s", st)
			}
			if !late && strings.Contains(st, "ATD") {
				t.Errorf("a dial given up on before ATD was dialled: %s", st)
			}
		})
	}
}

// A cleanup the DSP did not confirm after a failed open marks the line
// dirty: no new graph on top of a buffer the DSP may still use.
func TestModemLineStrandedOpenStopsTheLine(t *testing.T) {
	l, f, g, ev := newTestLine(t, 16000)
	opens := 0
	l.openGraph = func() (voiceGraph, error) {
		f.note("open")
		if opens++; opens == 1 {
			// What OpenGraph returns when GRAPH_OPEN got no reply and
			// neither did the CLOSE of its cleanup.
			return nil, fmt.Errorf("%w; and the cleanup failed: %w", errors.New("no reply from 0x1 within 2s"), dspvoice.ErrDirty)
		}
		return g, nil
	}
	f.onATH = func() { f.set() }
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err == nil {
		t.Fatal("answering with a graph that did not open succeeded")
	}
	l.mu.Lock()
	dirty := l.dirty
	l.mu.Unlock()
	if !dirty {
		t.Error("the DSP kept a buffer (ErrDirty in the cleanup), and the line was not marked dirty")
	}
	eventually(t, "the line free", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.cur == nil && len(l.rows) == 0 })
	if c, err := l.Dial(context.Background(), "0611234567"); err == nil {
		t.Errorf("the next call opened a new graph with a buffer stranded in the DSP: %s", f.steps())
		c.Hangup(context.Background())
	}
}

// An ATH that fails twice (the GL proxy timing out) still ends the call
// for the call manager, but the modem keeps it: the idle line hangs it up
// again, and the next dial is not taken for it.
func TestModemLineFailedHangup(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	var mu sync.Mutex
	broken := false
	l.at = func(ctx context.Context, cmd string) (string, error) {
		mu.Lock()
		failing := broken
		mu.Unlock()
		if cmd == "ATH" && failing {
			f.note("ATH(failed)")
			return "", errors.New("ubus: empty reply to ATH")
		}
		return f.at(ctx, cmd)
	}
	f.onATA = func() { f.set(rowTalking) }
	f.set(rowIncoming)
	call := <-ev.incoming
	if err := call.Answer(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	broken = true
	mu.Unlock()
	if err := call.Hangup(context.Background()); err == nil {
		t.Fatal("a hangup whose ATH failed reported success")
	}
	// The next dial while the modem still lists the forgotten call.
	f.onATD = func() { f.set(rowTalking, rowDialing) }
	dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer dcancel()
	if c, err := l.Dial(dctx, "0611234567"); err == nil {
		t.Error("a dial was reported answered while the far end had not answered (the row was the forgotten call's)")
		c.Hangup(context.Background())
	}
	if strings.Contains(f.steps(), "ATD") {
		t.Errorf("a dial went out over the forgotten call: %s", f.steps())
	}
	mu.Lock()
	broken = false
	mu.Unlock()
	f.onATH = func() { f.set() }
	eventually(t, "the forgotten call hung up", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.rows) == 0
	})
	if !strings.Contains(f.steps(), "ATH(failed) ATH(failed) close diag-stop") {
		t.Errorf("steps: %s", f.steps())
	}
}

// A dial binds to its own row: a call listed before it is not the dial's,
// whatever its state.
func TestModemLineDialBindsItsRow(t *testing.T) {
	l, f, _, ev := newTestLine(t, 16000)
	l.onIncoming = func(imsCall, string) {} // an incoming call the manager will turn away
	f.onATD = func() {
		f.set("+CLCC: 1,0,2,0,0,\"0611234567\",129\r\n")
		go func() {
			time.Sleep(20 * time.Millisecond)
			// A caller rings in while the dial rings out.
			f.set("+CLCC: 1,0,3,0,0,\"0611234567\",129\r\n", rowWaiting2)
			time.Sleep(20 * time.Millisecond)
			f.set("+CLCC: 1,0,0,0,0,\"0611234567\",129\r\n", rowWaiting2)
		}()
	}
	call, err := l.Dial(context.Background(), "0611234567")
	if err != nil {
		t.Fatal(err)
	}
	if !ev.got(CallStateRinging) || !ev.got(CallStateActive) {
		t.Errorf("events: %v", ev.states)
	}
	l.mu.Lock()
	idx := l.cur.index
	l.mu.Unlock()
	if idx != 1 {
		t.Errorf("the dial took row %d", idx)
	}
	f.onATH = func() { f.set() }
	call.Hangup(context.Background())
	if got := f.steps(); !strings.Contains(got, "AT+CHLD=11") {
		t.Errorf("with a second call listed the hangup went: %s", got)
	}
}
