package dspvoice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Diag is a running mudi-diag-helper and what the modem's messages have
// told so far about the current call.
type Diag struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	p     Profile
	vsid  uint32
	log   func(string, ...any)

	mu      sync.Mutex
	codec   string
	rate    int
	codecAt time.Time
	timing  Timing
	haveT   bool
	drained int
	failed  string
}

// StartDiag runs the helper and waits until the message groups are on.
func StartDiag(helper string, p Profile, vsid uint32, log func(string, ...any)) (*Diag, error) {
	args := []string{"watch"}
	for _, id := range p.IDs() {
		args = append(args, strconv.FormatUint(uint64(id), 16))
	}
	d := &Diag{cmd: exec.Command(helper, args...), p: p, vsid: vsid, log: log}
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
	ready := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			switch err := d.line(sc.Bytes()); {
			case err == errReady:
				ready <- nil
			case err != nil:
				select {
				case ready <- err:
				default:
				}
			}
		}
		select {
		case ready <- errors.New("the diagnostics helper ended"):
		default:
		}
	}()
	select {
	case err = <-ready:
	case <-time.After(15 * time.Second):
		err = errors.New("the diagnostics helper did not get ready")
	}
	if err != nil {
		d.Stop()
		return nil, err
	}
	return d, nil
}

var errReady = errors.New("ready")

// line takes one event of the helper.
func (d *Diag) line(raw []byte) error {
	var ev struct {
		Event string   `json:"event"`
		ID    string   `json:"id"`
		Args  []uint64 `json:"args"`
		Stage string   `json:"stage"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch ev.Event {
	case "ready":
		return errReady
	case "error":
		d.failed = ev.Stage
		return fmt.Errorf("the diagnostics helper failed at %s", ev.Stage)
	case "drained":
		d.drained++
	case "message":
		id64, _ := strconv.ParseUint(strings.TrimPrefix(ev.ID, "0x"), 16, 32)
		id := uint32(id64)
		if name, rate, ok := d.p.Codec(id, ev.Args); ok {
			if name != d.codec {
				d.log("call codec: %s", name)
			}
			d.codec, d.rate, d.codecAt = name, rate, time.Now()
		}
		if t, ok := d.p.Timing(id, ev.Args, d.vsid); ok && (t.Scoped || !d.timing.Scoped) {
			d.timing, d.haveT = t, true
		}
	}
	return nil
}

// Codec is the name of the call's codec, once known.
func (d *Diag) Codec() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.codec
}

// Settle waits until the call's codec and frame timing are known and have
// stopped changing: the network may switch the codec at the answer, and the
// modem holds its messages back until it is asked for them. ctx ends the
// wait when the call is gone.
func (d *Diag) Settle(ctx context.Context) (rate int, txRef uint32, err error) {
	start := time.Now()
	nextDrain := start
	for time.Since(start) < 25*time.Second {
		if !time.Now().Before(nextDrain) {
			io.WriteString(d.stdin, "drain\n")
			nextDrain = time.Now().Add(700 * time.Millisecond)
		}
		d.mu.Lock()
		ok := d.haveT && d.rate != 0 && d.drained >= 2 && time.Since(start) >= time.Second && time.Since(d.codecAt) >= 400*time.Millisecond
		rate, txRef = d.rate, d.timing.TxRef
		codec, failed := d.codec, d.failed
		d.mu.Unlock()
		switch {
		case ok:
			return rate, txRef, nil
		case failed != "":
			return 0, 0, fmt.Errorf("the diagnostics helper failed at %s", failed)
		case codec != "" && rate == 0 && time.Since(start) > 5*time.Second:
			return 0, 0, fmt.Errorf("the call's codec %s is not one this line carries", codec)
		}
		select {
		case <-ctx.Done():
			return 0, 0, errors.New("the call ended before its codec and timing were known")
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 0, 0, errors.New("the modem did not tell the call's codec and timing within 25 s")
}

// Stop ends the helper by closing its stdin, so that it turns the message
// groups off itself.
func (d *Diag) Stop() {
	d.stdin.Close()
	done := make(chan struct{})
	go func() { d.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		d.cmd.Process.Kill()
		<-done
	}
}
