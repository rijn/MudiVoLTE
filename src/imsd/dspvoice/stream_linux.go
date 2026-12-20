package dspvoice

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Stats counts what one call's stream did.
type Stats struct {
	TxSent, TxDone         uint64 // frames given to the DSP, frames it returned
	TxDelivered, TxDropped uint64 // what the vocoder did with them
	TxSkipped              uint64 // places on the 20 ms grid left out to keep the lead
	RxFrames, RxOther      uint64 // downlink frames; reads that came back without one
	LateMaxMs              float64
}

// Start sets the graph to the call's codec rate and starts it. The rate is
// the one the modem named for this call: a graph prepared at another rate
// carries silence.
func (g *Graph) Start(rate int) error {
	if g.ch == nil || g.buf == nil {
		return errClosed
	}
	timers, err := TimerFormat(g.ids, rate)
	if err != nil {
		return err
	}
	write, _ := WriteFormat(g.ids, rate)
	list := SubgraphList(g.ids)
	for _, step := range []struct {
		op      uint32
		payload []byte
	}{{OpSetCfg, timers}, {OpSetCfg, write}, {OpPrepare, list}, {OpStart, list}} {
		if err := g.ch.Command(step.op, step.payload); err != nil {
			return err
		}
	}
	return nil
}

// Run moves PCM until ctx ends: every 20 ms it takes one uplink frame from
// next and schedules it on the vocoder's grid (txRef is from the modem's
// timing message), and hands every downlink frame to sink. Frames are
// 16-bit little-endian mono at rate. Run leaves the graph started; Close
// ends it.
func (g *Graph) Run(ctx context.Context, rate int, txRef uint32, next func(frame []byte), sink func(frame []byte)) (st Stats, err error) {
	// Once ctx has ended the call is over: a reply that no longer comes
	// is the end of the call, not a failure of the stream.
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = nil
		}
	}()
	if g.ch == nil || g.buf == nil {
		return st, errClosed
	}
	if err := checkRate(rate); err != nil {
		return st, err
	}
	size := uint32(rate / 50 * 2)
	phys, handle, ch := g.buf.Physical, g.handle, g.ch

	ch.Event = func(p Packet) bool {
		t, err := ParseTracking(p, g.ids)
		if err != nil {
			return false
		}
		if t.Delivered {
			st.TxDelivered++
		} else {
			st.TxDropped++
		}
		return true
	}
	defer func() { ch.Event = func(p Packet) bool { return p.Opcode == OpTracking } }()

	// Downlink: the read endpoint fills whichever of the queued slots it
	// likes; a filled slot goes straight back.
	reads := map[uint32]int{}
	queue := func(i int) error {
		token, err := ch.Send(g.ids.Read, OpRead, words(
			phys+uint32(rxSlots[i]), 0, handle, size,
			phys+uint32(rxMeta[i]), 0, handle, uint32(rxMetaLen)))
		reads[token] = i
		return err
	}
	for i := range rxSlots {
		if err := queue(i); err != nil {
			return st, err
		}
	}
	downlink := func() error {
		for _, p := range ch.Take(func(p Packet) bool { _, ok := reads[p.Token]; return ok && p.Source == g.ids.Read }) {
			i := reads[p.Token]
			delete(reads, p.Token)
			w := make([]uint32, len(p.Payload)/4)
			for k := range w {
				w[k] = binary.LittleEndian.Uint32(p.Payload[4*k:])
			}
			// status, address, -, handle, size
			if p.Opcode != OpReadDone || len(w) < 5 || w[0] != 0 || w[1] != phys+uint32(rxSlots[i]) || w[4] != size {
				st.RxOther++ // cancelled at the end of the call: the slot is not queued again
				continue
			}
			frame, err := g.buf.Read(rxSlots[i], int(size))
			if err != nil {
				return err
			}
			st.RxFrames++
			if err := queue(i); err != nil {
				return err
			}
			sink(frame)
		}
		return nil
	}

	now := ClockUs()
	first, _, err := FirstDelivery(now, txRef)
	if err != nil {
		return st, err
	}
	var writes [len(txSlots)]uint32
	frame := make([]byte, size)
	start := time.Now()
	var place uint64
	for sub := uint64(0); ctx.Err() == nil; sub++ {
		i := int(sub % uint64(len(txSlots)))
		if writes[i] != 0 { // the slot's last frame must be back before it is reused
			p, err := ch.Wait(g.ids.Write, writes[i], 2*time.Second)
			if err != nil {
				return st, err
			}
			if p.Opcode != OpWriteDone {
				return st, fmt.Errorf("unexpected reply %#x to a frame", p.Opcode)
			}
			writes[i] = 0
			st.TxDone++
		}
		next(frame)
		if err := g.buf.Write(txSlots[i], frame); err != nil {
			return st, err
		}
		var delivery, skipped uint64
		place, delivery, skipped = NextDelivery(first, place, ClockUs())
		st.TxSkipped += skipped
		md, err := Metadata(delivery, uint32(sub+1))
		if err != nil {
			return st, err
		}
		if err := g.buf.Write(txMeta[i], md); err != nil {
			return st, err
		}
		// address, -, handle, size, timestamp (2), flags, then the metadata
		if writes[i], err = ch.Send(g.ids.Write, OpWrite, words(
			phys+uint32(txSlots[i]), 0, handle, size, 0, 0, 0x10,
			phys+uint32(txMeta[i]), 0, handle, MetadataLen)); err != nil {
			return st, err
		}
		st.TxSent++
		place++
		tick := start.Add(time.Duration(place) * 20 * time.Millisecond)
		if late := time.Since(tick).Seconds() * 1000; late > st.LateMaxMs {
			st.LateMaxMs = late
		}
		if time.Since(tick) > 500*time.Millisecond {
			return st, errors.New("the stream fell more than 500 ms behind")
		}
		for {
			if err := downlink(); err != nil {
				return st, err
			}
			if !time.Now().Before(tick) {
				break
			}
			if err := ch.Pump(tick); err != nil {
				return st, err
			}
		}
	}
	return st, nil
}
