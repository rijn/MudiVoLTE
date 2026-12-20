package main

// The line on the modem's own voice stack ("built-in" mode): the modem holds
// the IMS registration and the call, this daemon drives it with AT commands
// and carries the audio as PCM through a voice graph of its own in the
// modem's DSP (package dspvoice). To the call manager it is the same
// imsDialer and imsCall as the daemon's own IMS stack.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/xarvel/MudiVoLTE/src/imsd/dspvoice"
)

// voiceGraph and voiceDiag are what a call needs of dspvoice; tests use fakes.
type voiceGraph interface {
	Start(rate int) error
	Run(ctx context.Context, rate int, txRef uint32, next func([]byte), sink func([]byte)) (dspvoice.Stats, error)
	Close() error
}

type voiceDiag interface {
	Settle(ctx context.Context) (rate int, txRef uint32, err error)
	Codec() string
	Stop()
}

// netAudio is the network side of the bridge.
type netAudio interface {
	audioLeg
	describe() string
}

// legMaker is a network call that brings its own audio leg instead of RTP.
type legMaker interface {
	makeLeg() (netAudio, error)
}

// networkLeg is the bridge's leg for a network call.
func networkLeg(call imsCall, logger *slog.Logger) (netAudio, error) {
	if m, ok := call.(legMaker); ok {
		return m.makeLeg()
	}
	return newIMSLeg(call, logger)
}

type modemLine struct {
	at        atRunner
	log       *slog.Logger
	openGraph func() (voiceGraph, error)
	startDiag func() (voiceDiag, error)
	poll      time.Duration

	onIncoming func(call imsCall, from string)
	onEvent    func(call imsCall, state CallState)

	mu sync.Mutex
	// up: a session follows the modem's calls (watch runs). Without it
	// nobody would see a dialled call listed or ended, so Dial refuses.
	up  bool
	cur *modemCall // the call the line carries
	// extra holds incoming calls the modem listed while the line was busy,
	// by row index: offered to the call manager, which turns them away.
	// A row is offered once and forgotten when it leaves the list.
	extra map[int]*modemCall
	rows  []dspvoice.ModemCall // the modem's voice calls at the last look
	stray int                  // looks in a row at a call no one carries
	dirty bool                 // the DSP kept a buffer: no calls until the router restarts
	seq   int
}

type modemCall struct {
	l      *modemLine
	id     string
	dir    CallDirection
	ctx    context.Context
	cancel context.CancelFunc
	states chan dspvoice.ModemCallState // for a dial in progress

	// Under l.mu, kept by the watcher.
	index   int  // the call's row in the modem's list (+CLCC <idx>); 0 until known
	waiting bool // it rang while the line carried another call
	gone    int  // looks in a row without the call's row
	last    dspvoice.ModemCallState

	// users are Start and the stream on the graph: finish closes the graph
	// only after they are done (the graph is not safe for concurrent use,
	// and after Close it has no channel and no buffer).
	users sync.WaitGroup

	mu      sync.Mutex
	g       voiceGraph
	d       voiceDiag
	rate    int
	txRef   uint32
	legMade bool
	once    sync.Once
	ended   bool
	// An outgoing call is in the modem's list only some time after ATD:
	// until it has been seen there, an empty list does not mean it ended.
	seen     bool
	finished bool // finish has begun: no graph or helper may be kept
}

var errCallOver = errors.New("the call ended while its audio was set up")

func (l *modemLine) cmd(ctx context.Context, line string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return l.at(ctx, line)
}

// ok runs a command that must answer OK.
func (l *modemLine) ok(ctx context.Context, line string) error {
	reply, err := l.cmd(ctx, line)
	if err != nil {
		return err
	}
	if !strings.Contains(reply, "OK") {
		return fmt.Errorf("%s: the modem answered %q", atLabel(line), strings.TrimSpace(reply))
	}
	return nil
}

// newCall needs l.mu.
func (l *modemLine) newCall(dir CallDirection, index int) *modemCall {
	l.seq++
	ctx, cancel := context.WithCancel(context.Background())
	return &modemCall{l: l, id: fmt.Sprintf("modem-%d", l.seq), dir: dir, ctx: ctx, cancel: cancel,
		index: index, last: -1, states: make(chan dspvoice.ModemCallState, 8)}
}

// setUp opens dialling for a session that watches the modem's calls, and
// closes it when the session ends.
func (l *modemLine) setUp(up bool) {
	l.mu.Lock()
	l.up = up
	if !up {
		l.rows, l.stray = nil, 0
	}
	l.mu.Unlock()
}

// watch follows the modem's call list until ctx ends: it reports incoming
// calls, the progress of an outgoing one and the end of either.
func (l *modemLine) watch(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(l.poll):
		}
		reply, err := l.cmd(ctx, "AT+CLCC")
		calls, ok := dspvoice.ParseCLCC(reply)
		if err != nil || !ok {
			continue // no list is not an empty list
		}
		l.look(ctx, calls)
	}
}

func ringing(c dspvoice.ModemCall) bool {
	return c.Incoming && (c.State == dspvoice.ModemIncoming || c.State == dspvoice.ModemWaiting)
}

// A call no one carries on an idle line is hung up after strayLooks looks
// in a row, and again every strayRetry looks while the modem keeps it.
const (
	strayLooks = 3
	strayRetry = 20
)

// look handles one reading of the modem's call list. Every call of the line
// is tied to its row by index: with a second call listed (call waiting)
// neither "the list is empty" nor the first row says anything about the
// line's own call.
func (l *modemLine) look(ctx context.Context, calls []dspvoice.ModemCall) {
	listed := make(map[int]dspvoice.ModemCall, len(calls))
	for _, c := range calls {
		listed[c.Index] = c
	}
	type offer struct {
		c     *modemCall
		from  string
		extra bool
	}
	var (
		offers  []offer
		left    []*modemCall // turned-away calls whose rows are gone
		strays  []int
		ended   bool
		changed bool
		state   dspvoice.ModemCallState
	)

	l.mu.Lock()
	l.rows = calls
	for i, x := range l.extra {
		if _, ok := listed[i]; !ok {
			delete(l.extra, i)
			left = append(left, x)
		}
	}
	cur := l.cur
	if cur != nil {
		l.stray = 0
		if cur.index == 0 && cur.dir == CallOutgoing {
			// The dial's call: the first outgoing row that is no one
			// else's (Dial refuses while the modem lists any call).
			for _, c := range calls {
				if !c.Incoming && l.extra[c.Index] == nil {
					cur.index = c.Index
					cur.mu.Lock()
					cur.seen = true
					cur.mu.Unlock()
					break
				}
			}
		}
		row, ok := listed[cur.index]
		switch {
		case ok:
			cur.gone = 0
			if row.State != cur.last {
				cur.last, state, changed = row.State, row.State, true
			}
		case cur.index == 0:
			// Before ATD, or the modem has not listed the call yet. One
			// that never shows up is Dial's to give up on.
		case cur.dir == CallIncoming:
			ended = true
		default:
			if cur.gone++; cur.gone >= 2 {
				ended = true
			}
		}
	}
	for _, c := range calls {
		if cur != nil && c.Index == cur.index {
			continue
		}
		if x := l.extra[c.Index]; x != nil {
			if l.cur == nil && x.isEnded() {
				strays = append(strays, c.Index) // turned away, and the modem keeps it
			}
			continue
		}
		switch {
		case ringing(c) && l.cur == nil:
			n := l.newCall(CallIncoming, c.Index)
			l.cur = n
			offers = append(offers, offer{c: n, from: c.Number})
		case ringing(c):
			n := l.newCall(CallIncoming, c.Index)
			n.waiting = true
			if l.extra == nil {
				l.extra = map[int]*modemCall{}
			}
			l.extra[c.Index] = n
			offers = append(offers, offer{c: n, from: c.Number, extra: true})
		case cur == nil:
			strays = append(strays, c.Index) // active, held or dialled, and no one's
		}
	}
	hangStrays := false
	if cur == nil && l.cur == nil {
		if len(strays) == 0 {
			l.stray = 0
		} else if l.stray++; l.stray == strayLooks || (l.stray > strayLooks && (l.stray-strayLooks)%strayRetry == 0) {
			hangStrays = true
		}
	}
	l.mu.Unlock()

	for _, x := range left {
		x.remoteEnd()
	}
	if ended {
		cur.remoteEnd()
	}
	if changed {
		select {
		case cur.states <- state:
		default:
		}
	}
	for _, o := range offers {
		if o.extra {
			// The call manager turns it away (the line is busy): that
			// must not hold up the watch of the line's own call.
			go l.onIncoming(o.c, o.from)
		} else {
			l.onIncoming(o.c, o.from)
		}
	}
	if hangStrays {
		l.hangStrays(ctx, strays, len(strays) == len(calls))
	}
}

// hangStrays ends calls the modem has and the line does not carry: one an
// ATH did not end, or a dial the daemon gave up on just as the modem took
// it. Such a call would go on in silence, and the next dial would be taken
// for it.
func (l *modemLine) hangStrays(ctx context.Context, idx []int, all bool) {
	l.log.Warn("line: the modem has a call no one carries, hanging it up", "calls", idx)
	if all {
		if err := l.ok(ctx, "ATH"); err != nil {
			l.log.Warn("line: hanging up a stray call", "err", err)
		}
		return
	}
	for _, i := range idx {
		if err := l.ok(ctx, fmt.Sprintf("AT+CHLD=1%d", i)); err != nil {
			l.log.Warn("line: hanging up a stray call", "index", i, "err", err)
		}
	}
}

func (l *modemLine) clear(c *modemCall) {
	l.mu.Lock()
	if l.cur == c {
		l.cur = nil
	}
	l.mu.Unlock()
}

// releaseCmds are the commands that end call c on the modem, the next one
// tried when the one before fails. ATH ends every call the modem has, so
// with another call listed only c's row is released (AT+CHLD=1<idx>,
// 3GPP TS 27.007); a call that rang while the line was busy falls back to
// AT+CHLD=0, user-determined busy for a waiting call.
func (l *modemLine) releaseCmds(c *modemCall) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	one := fmt.Sprintf("AT+CHLD=1%d", c.index)
	if c.waiting {
		return []string{one, "AT+CHLD=0"}
	}
	if c.index != 0 {
		for _, r := range l.rows {
			if r.Index != c.index {
				return []string{one, "ATH"}
			}
		}
	}
	return []string{"ATH", "ATH"}
}

// release asks the modem to end the call.
func (c *modemCall) release() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var err error
	for _, cmd := range c.l.releaseCmds(c) {
		if err = c.l.ok(ctx, cmd); err == nil {
			return nil
		}
	}
	return err
}

func (c *modemCall) isEnded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ended
}

func (c *modemCall) isSeen() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seen
}

// dialListWait is how long a call may take to appear in the modem's list
// after ATD; replaced in tests.
var dialListWait = 15 * time.Second

var dialable = regexp.MustCompile(`^\+?[0-9*#]{2,20}$`)

// Dial places a call and returns once the far end has answered.
func (l *modemLine) Dial(ctx context.Context, to string) (imsCall, error) {
	if !dialable.MatchString(to) {
		return nil, &dialError{Code: 484, Reason: "Address Incomplete"}
	}
	l.mu.Lock()
	switch {
	case l.dirty || !l.up:
		l.mu.Unlock()
		return nil, &dialError{Code: 503, Reason: "Service Unavailable"}
	case l.cur != nil || len(l.rows) > 0:
		// The modem lists a call: one the line carries or turns away, or
		// one an ATH did not end. ATD would hold it or be taken for it.
		l.mu.Unlock()
		return nil, &dialError{Code: 486, Reason: "Busy Here"}
	}
	c := l.newCall(CallOutgoing, 0)
	l.cur = c
	l.mu.Unlock()
	l.onEvent(c, CallStateDialing)

	atd := false
	fail := func(err error) (imsCall, error) {
		if atd {
			c.abandon()
		} else {
			c.drop()
		}
		return nil, err
	}
	// The graph has to be there before the modem sets the call up.
	if err := c.prepare(); err != nil {
		l.log.Error("outgoing: voice graph", "err", err)
		return fail(&dialError{Code: 503, Reason: "Service Unavailable"})
	}
	if err := dialOver(ctx, c); err != nil {
		return fail(err) // given up on while the graph opened: nothing dialled
	}
	// ATD runs to its answer whatever happens to ctx meanwhile: the modem
	// may take the line even when its answer is lost, so from here on any
	// way out but the answer releases the call.
	atd = true
	if err := l.ok(context.Background(), "ATD"+to+";"); err != nil {
		l.log.Warn("outgoing: dialling", "err", err)
		return fail(&dialError{Code: 503, Reason: "Service Unavailable"})
	}
	if err := dialOver(ctx, c); err != nil {
		return fail(err)
	}
	listed := time.After(dialListWait)
	for {
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-listed:
			if !c.isSeen() {
				l.log.Warn("outgoing: the modem accepted ATD but never listed the call")
				return fail(&dialError{Code: 503, Reason: "Service Unavailable"})
			}
		case <-c.ctx.Done():
			// The call left the modem's list (refused, busy, no answer) or
			// was hung up. Released all the same: a call the daemon gave
			// up on must not ring on.
			c.abandon()
			return nil, &dialError{Code: 480, Reason: "Temporarily Unavailable"}
		case s := <-c.states:
			switch s {
			case dspvoice.ModemAlerting:
				l.onEvent(c, CallStateRinging)
			case dspvoice.ModemActive:
				if err := c.startAudio(); err != nil {
					l.log.Error("outgoing: audio", "err", err)
					return fail(&dialError{Code: 503, Reason: "Service Unavailable"})
				}
				l.onEvent(c, CallStateActive)
				return c, nil
			}
		}
	}
}

// dialOver tells whether a dial has been given up on: by the caller of Dial,
// or by a hangup of the call.
func dialOver(ctx context.Context, c *modemCall) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.ctx.Err() != nil {
		return errors.New("the call was hung up while it was set up")
	}
	return nil
}

// prepare starts the diagnostics and opens the graph.
func (c *modemCall) prepare() error {
	d, err := c.l.startDiag()
	if err != nil {
		return fmt.Errorf("diagnostics: %w", err)
	}
	g, err := c.l.openGraph()
	c.mu.Lock()
	finished := c.finished
	if !finished {
		c.d = d
		if err == nil {
			c.g = g
		}
	}
	c.mu.Unlock()
	if finished {
		// The call ended while they were being set up: finish has already
		// run and would never release them.
		if err == nil {
			if cerr := g.Close(); cerr != nil {
				c.l.log.Error("call: closing the voice graph; no calls until the router restarts", "err", cerr)
				c.l.setDirty()
			}
		}
		d.Stop()
		return errCallOver
	}
	if errors.Is(err, dspvoice.ErrDirty) {
		c.l.setDirty()
	}
	return err
}

func (l *modemLine) setDirty() {
	l.mu.Lock()
	l.dirty = true
	l.mu.Unlock()
}

// enter lets Start or the stream use the graph; false once the call is
// finishing. Each true is followed by users.Done.
func (c *modemCall) enter() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return false
	}
	c.users.Add(1)
	return true
}

// startAudio learns the answered call's codec and starts the graph at its rate.
func (c *modemCall) startAudio() error {
	if !c.enter() {
		return errCallOver
	}
	defer c.users.Done()
	rate, txRef, err := c.d.Settle(c.ctx)
	if err != nil {
		return err
	}
	if err := c.g.Start(rate); err != nil {
		return err
	}
	if c.ctx.Err() != nil {
		return errCallOver // ended while the graph started
	}
	c.mu.Lock()
	c.rate, c.txRef = rate, txRef
	c.mu.Unlock()
	return nil
}

// finish releases what the call holds: once, whoever ends it.
func (c *modemCall) finish() {
	c.once.Do(func() {
		c.cancel()
		c.mu.Lock()
		c.finished = true
		g, d := c.g, c.d
		c.mu.Unlock()
		idle := make(chan struct{})
		go func() { c.users.Wait(); close(idle) }()
		select {
		case <-idle:
		case <-time.After(5 * time.Second):
			c.l.log.Error("call: the audio stream does not stop")
			select {
			case <-idle:
			case <-time.After(25 * time.Second):
				// Closing the graph under a running stream could crash
				// the daemon: the graph and its buffer stay as they are.
				c.l.log.Error("call: the voice graph is still in use; no calls until the router restarts")
				c.l.setDirty()
				g = nil
			}
		}
		if g != nil {
			if err := g.Close(); err != nil {
				c.l.log.Error("call: closing the voice graph; no calls until the router restarts", "err", err)
				c.l.setDirty()
			}
		}
		if d != nil {
			d.Stop()
		}
		c.l.clear(c)
	})
}

// remoteEnd is the call leaving the modem's list.
func (c *modemCall) remoteEnd() {
	c.mu.Lock()
	was := c.ended
	c.ended = true
	c.mu.Unlock()
	if !was {
		c.l.onEvent(c, CallStateEnded)
	}
	c.finish()
}

func (c *modemCall) hangup() error {
	c.mu.Lock()
	ended := c.ended
	c.ended = true
	c.mu.Unlock()
	var err error
	if !ended {
		err = c.release()
	}
	c.finish()
	return err
}

// abandon ends a dial the daemon gives up on after ATD went out: the modem
// may have the call whoever ended it before, so it is released anyway.
func (c *modemCall) abandon() {
	c.mu.Lock()
	c.ended = true
	c.mu.Unlock()
	if err := c.release(); err != nil {
		c.l.log.Warn("outgoing: hanging up a dial given up on", "err", err)
	}
	c.finish()
}

// drop ends a dial before ATD: the modem has nothing to release.
func (c *modemCall) drop() {
	c.mu.Lock()
	c.ended = true
	c.mu.Unlock()
	c.finish()
}

func (c *modemCall) ID() string               { return c.id }
func (c *modemCall) Direction() CallDirection { return c.dir }
func (c *modemCall) Ring() error              { return nil } // the network rings the caller itself

// Answer opens the graph, answers and starts the audio.
func (c *modemCall) Answer(ctx context.Context) error {
	l := c.l
	l.mu.Lock()
	dirty := l.dirty
	mine := l.cur == c
	if !mine && l.cur == nil && l.extra[c.index] == c {
		// It rang while the line was busy, and the line is free now.
		delete(l.extra, c.index)
		l.cur, c.waiting, mine = c, false, true
	}
	l.mu.Unlock()
	switch {
	case dirty:
		c.hangup()
		return errors.New("the voice graph needs a router restart")
	case !mine:
		c.hangup()
		return errors.New("the line carries another call")
	}
	err := c.prepare()
	if err == nil {
		err = l.ok(ctx, "ATA")
	}
	if err == nil {
		err = c.startAudio()
	}
	if err != nil {
		c.hangup()
		return err
	}
	return nil
}

func (c *modemCall) Reject(context.Context, int, string) error { return c.hangup() }
func (c *modemCall) Hangup(context.Context) error              { return c.hangup() }

var vtsDigit = regexp.MustCompile(`^[0-9*#A-D]$`)

func (c *modemCall) SendDTMF(ctx context.Context, digits string) error {
	for _, d := range digits {
		if !vtsDigit.MatchString(string(d)) {
			continue
		}
		if err := c.l.ok(ctx, "AT+VTS="+string(d)); err != nil {
			return err
		}
	}
	return nil
}

func (c *modemCall) Media() NetMedia {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rate == 0 {
		return NetMedia{}
	}
	return NetMedia{Negotiated: true, Codec: c.d.Codec(), ClockRate: c.rate}
}

var errNoRTP = errors.New("the modem carries this call's media")

func (c *modemCall) ReadPacket(context.Context) ([]byte, net.Addr, error) { return nil, nil, errNoRTP }
func (c *modemCall) WriteRTP(context.Context, []byte) error               { return errNoRTP }

// dspLeg is the call's audio for the bridge: 16 kHz frames of 20 ms on the
// bridge's side, PCM at the codec's rate on the DSP's side.
type dspLeg struct {
	c        *modemCall
	rate     int
	txRef    uint32
	up       chan []int16
	toDSP    *resampler
	fromDSP  *resampler
	codec    string
	lastStat dspvoice.Stats
}

func (c *modemCall) makeLeg() (netAudio, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.finished:
		return nil, errors.New("the call has ended")
	case c.rate == 0 || c.g == nil:
		return nil, errors.New("the call has no audio yet")
	case c.legMade:
		return nil, errors.New("the call's audio is already in use")
	}
	c.legMade = true
	return &dspLeg{c: c, rate: c.rate, txRef: c.txRef, up: make(chan []int16, 3),
		toDSP: newDownsampler(), fromDSP: newUpsampler(), codec: c.d.Codec()}, nil
}

func (l *dspLeg) describe() string {
	return fmt.Sprintf("%s through the modem, PCM %d Hz", l.codec, l.rate)
}

func (l *dspLeg) Run(ctx context.Context, sink func([]int16)) error {
	if !l.c.enter() {
		return errors.New("the call has ended")
	}
	defer l.c.users.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(l.c.ctx, cancel)
	defer stop()
	next := func(frame []byte) {
		var pcm []int16
		select {
		case pcm = <-l.up:
		default: // nothing from the phone: silence
		}
		if pcm != nil && l.rate == 8000 {
			pcm = l.toDSP.down(pcm)
		}
		for i := 0; i < len(frame)/2; i++ {
			var v int16
			if i < len(pcm) {
				v = pcm[i]
			}
			binary.LittleEndian.PutUint16(frame[2*i:], uint16(v))
		}
	}
	out := func(frame []byte) {
		pcm := make([]int16, len(frame)/2)
		for i := range pcm {
			pcm[i] = int16(binary.LittleEndian.Uint16(frame[2*i:]))
		}
		if l.rate == 8000 {
			pcm = l.fromDSP.up(pcm)
		}
		sink(pcm)
	}
	st, err := l.c.g.Run(ctx, l.rate, l.txRef, next, out)
	l.c.l.log.Info("call: audio through the modem ended", "to_network", st.TxDelivered, "dropped", st.TxDropped,
		"skipped", st.TxSkipped, "from_network", st.RxFrames, "late_max_ms", int(st.LateMaxMs), "err", err)
	if err != nil && l.c.ctx.Err() == nil {
		go l.c.hangup() // a broken stream is a dead call
		l.c.l.onEvent(l.c, CallStateFailed)
	}
	return err
}

func (l *dspLeg) WriteFrame(_ context.Context, pcm []int16) error {
	frame := append([]int16(nil), pcm...)
	for {
		select {
		case l.up <- frame:
			return nil
		default:
		}
		select { // full: the oldest frame goes
		case <-l.up:
		default:
		}
	}
}
