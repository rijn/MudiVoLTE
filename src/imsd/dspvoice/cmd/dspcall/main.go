// dspcall answers one incoming call on the modem's own voice stack, plays a
// 500 Hz tone to the caller and records what the caller says: a test of the
// voice graph, the diagnostics helper and the kernel module together.
//
// usage: dspcall ALLOWED WAIT HOLD OUT
//
//	ALLOWED  endings of the caller numbers to answer, comma separated
//	WAIT     seconds to wait for the call
//	HOLD     seconds to keep it
//	OUT      file for the received PCM (16-bit little-endian mono)
//
// The modem must run its own IMS, the mudi_voicemem module must be loaded
// and mudi-diag-helper must lie next to this binary.
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xarvel/MudiVoLTE/src/imsd/dspvoice"
)

func logf(format string, args ...any) {
	fmt.Printf("%s "+format+"\n", append([]any{time.Now().Format("15:04:05.000")}, args...)...)
}

var atAllowed = regexp.MustCompile(`^AT(\+CLCC|A|H)$`)

func at(cmd string) string {
	if !atAllowed.MatchString(cmd) {
		return ""
	}
	payload, _ := json.Marshal(map[string]any{"cmd": cmd, "timeout": 5, "sub_id": 1})
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ubus", "call", "modem.CPU.AT", "get_result_AT", string(payload)).Output()
	if err != nil {
		return ""
	}
	var r struct {
		Data string `json:"data"`
	}
	json.Unmarshal(out, &r)
	return r.Data
}

type call struct {
	dir, state int
	number     string
}

var clccRow = regexp.MustCompile(`\+CLCC:\s*\d+,\s*([01]),\s*(\d+),\s*(\d+),\s*[01](?:,\s*"([^"]*)")?`)

// voiceCalls lists the voice calls; ok is false when the modem did not answer.
func voiceCalls() (calls []call, ok bool) {
	data := at("AT+CLCC")
	if !strings.Contains(data, "OK") {
		return nil, false
	}
	for _, m := range clccRow.FindAllStringSubmatch(data, -1) {
		if m[3] != "0" { // data-mode rows are always there
			continue
		}
		dir, _ := strconv.Atoi(m[1])
		state, _ := strconv.Atoi(m[2])
		calls = append(calls, call{dir, state, m[4]})
	}
	return calls, true
}

// diag is the running helper and what its messages have told so far.
type diag struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	ready chan error

	mu      sync.Mutex
	codec   string
	rate    int
	codecAt time.Time
	timing  dspvoice.Timing
	haveT   bool
	drained int
}

func startDiag(p dspvoice.Profile, vsid uint32) (*diag, error) {
	self, _ := os.Executable()
	args := []string{"watch"}
	for _, id := range p.IDs() {
		args = append(args, fmt.Sprintf("%x", id))
	}
	d := &diag{cmd: exec.Command(filepath.Join(filepath.Dir(self), "mudi-diag-helper"), args...), ready: make(chan error, 1)}
	d.cmd.Stderr = os.Stderr
	var err error
	if d.stdin, err = d.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := d.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := d.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			var ev struct {
				Event string   `json:"event"`
				ID    string   `json:"id"`
				Args  []uint64 `json:"args"`
				Stage string   `json:"stage"`
			}
			if json.Unmarshal(sc.Bytes(), &ev) != nil {
				continue
			}
			switch ev.Event {
			case "ready":
				d.ready <- nil
			case "error":
				logf("diag helper: error at %s", ev.Stage)
				select {
				case d.ready <- fmt.Errorf("helper failed at %s", ev.Stage):
				default:
				}
			case "drained":
				d.mu.Lock()
				d.drained++
				d.mu.Unlock()
			case "message":
				id64, _ := strconv.ParseUint(strings.TrimPrefix(ev.ID, "0x"), 16, 32)
				id := uint32(id64)
				d.mu.Lock()
				if name, rate, ok := p.Codec(id, ev.Args); ok {
					logf("diag: codec %s, %d Hz", name, rate)
					d.codec, d.rate, d.codecAt = name, rate, time.Now()
				}
				if t, ok := p.Timing(id, ev.Args, vsid); ok && (t.Scoped || !d.timing.Scoped) {
					if !d.haveT || t.Scoped != d.timing.Scoped {
						logf("diag: timing tx=%d rx=%d scoped=%v (message %s)", t.TxRef, t.RxRef, t.Scoped, ev.ID)
					}
					d.timing, d.haveT = t, true
				}
				d.mu.Unlock()
			}
		}
	}()
	select {
	case err := <-d.ready:
		if err != nil {
			d.stop()
			return nil, err
		}
	case <-time.After(15 * time.Second):
		d.stop()
		return nil, fmt.Errorf("the helper did not get ready")
	}
	return d, nil
}

// stop ends the helper by closing its stdin, so that it turns the message
// groups off itself.
func (d *diag) stop() {
	d.stdin.Close()
	done := make(chan struct{})
	go func() { d.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		d.cmd.Process.Kill()
		logf("diag helper killed: it did not stop")
	}
}

// settle waits until the codec and the timing are known and have stopped
// changing: the network may switch the codec at the answer, and the modem
// holds its messages back until it is asked to send them.
func (d *diag) settle(answered time.Time) (int, uint32, error) {
	nextDrain := time.Now()
	for time.Since(answered) < 25*time.Second {
		if !time.Now().Before(nextDrain) {
			io.WriteString(d.stdin, "drain\n")
			nextDrain = time.Now().Add(700 * time.Millisecond)
		}
		d.mu.Lock()
		ok := d.haveT && d.rate != 0 && d.drained >= 2 && time.Since(answered) >= time.Second && time.Since(d.codecAt) >= 400*time.Millisecond
		rate, ref, codec := d.rate, d.timing.TxRef, d.codec
		d.mu.Unlock()
		if ok {
			return rate, ref, nil
		}
		if codec != "" && rate == 0 && time.Since(answered) > 5*time.Second {
			return 0, 0, fmt.Errorf("the call's codec %s is not one this code carries", codec)
		}
		if calls, ok := voiceCalls(); ok && len(calls) == 0 {
			return 0, 0, fmt.Errorf("the call ended before its codec and timing were known")
		}
		time.Sleep(100 * time.Millisecond)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return 0, 0, fmt.Errorf("no codec and timing within 25 s (codec %q, timing %v, drains %d)", d.codec, d.haveT, d.drained)
}

func run() error {
	if len(os.Args) != 5 {
		return fmt.Errorf("usage: dspcall ALLOWED WAIT HOLD OUT")
	}
	allowed := strings.Split(os.Args[1], ",")
	wait, _ := strconv.Atoi(os.Args[2])
	hold, _ := strconv.Atoi(os.Args[3])
	vsid := uint32(dspvoice.VSIDSim1)

	profile, err := dspvoice.ProfileFor(dspvoice.Catalogue)
	if err != nil {
		return err
	}
	if dspvoice.ClockUs() == 0 {
		return fmt.Errorf("the CPU counter cannot be read")
	}
	logf("armed: modem %s, waiting %d s for a call, holding %d s", profile.Name, wait, hold)

	for deadline := time.Now().Add(time.Duration(wait) * time.Second); ; time.Sleep(500 * time.Millisecond) {
		if time.Now().After(deadline) {
			return fmt.Errorf("no call from an allowed number")
		}
		calls, _ := voiceCalls()
		found := false
		for _, c := range calls {
			if c.dir != 1 || (c.state != 4 && c.state != 5) {
				continue
			}
			for _, a := range allowed {
				found = found || (a != "" && strings.HasSuffix(c.number, a))
			}
		}
		if found {
			break
		}
	}
	logf("incoming call from an allowed number")

	d, err := startDiag(profile, vsid)
	if err != nil {
		return fmt.Errorf("diagnostics: %w", err)
	}
	defer d.stop()
	logf("diag helper ready")

	g, err := dspvoice.OpenGraph(vsid, func(f string, a ...any) { logf("dsp: "+f, a...) })
	if err != nil {
		return fmt.Errorf("open the graph: %w", err)
	}
	// From here on: hang up, then close the graph, whatever happens.
	defer func() {
		if calls, ok := voiceCalls(); !ok || len(calls) > 0 {
			logf("ATH -> %q", strings.TrimSpace(at("ATH")))
			time.Sleep(1500 * time.Millisecond)
		}
		if err := g.Close(); err != nil {
			logf("CLOSE FAILED: %v", err)
		} else {
			logf("graph closed cleanly")
		}
	}()

	reply := strings.TrimSpace(at("ATA"))
	logf("ATA -> %q", reply)
	if !strings.Contains(reply, "OK") {
		return fmt.Errorf("the modem did not answer the call")
	}
	rate, txRef, err := d.settle(time.Now())
	if err != nil {
		return err
	}
	logf("native rate %d Hz, tx reference %d, clock %d", rate, txRef, dspvoice.ClockUs())
	if err := g.Start(rate); err != nil {
		return fmt.Errorf("start the graph: %w", err)
	}
	logf("graph started")

	out, err := os.Create(os.Args[4])
	if err != nil {
		return err
	}
	defer out.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(hold)*time.Second)
	defer cancel()
	go func() { // the caller may hang up first
		for ctx.Err() == nil {
			time.Sleep(2 * time.Second)
			if calls, ok := voiceCalls(); ok && len(calls) == 0 {
				logf("the call is gone")
				cancel()
			}
		}
	}()
	var n, peak, loud int
	tone := func(frame []byte) {
		for i := 0; i < len(frame)/2; i++ {
			binary.LittleEndian.PutUint16(frame[2*i:], uint16(int16(6000*math.Sin(2*math.Pi*500*float64(n)/float64(rate)))))
			n++
		}
	}
	sink := func(frame []byte) {
		out.Write(frame)
		p := 0
		for i := 0; i+1 < len(frame); i += 2 {
			v := int(int16(binary.LittleEndian.Uint16(frame[i:])))
			if v < 0 {
				v = -v
			}
			if v > p {
				p = v
			}
		}
		if p > 0 {
			loud++
		}
		if p > peak {
			peak = p
		}
	}
	st, err := g.Run(ctx, rate, txRef, tone, sink)
	logf("stream: %+v; rx peak %d, frames with sound %d", st, peak, loud)
	return err
}

func main() {
	err := run()
	if err != nil {
		logf("FAILED: %v", err)
		os.Exit(1)
	}
	logf("ok")
}
