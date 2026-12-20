package dspvoice

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"
)

// Layout of the shared buffer: eight uplink and eight downlink frame slots
// with a metadata slot each, and one page for the GRAPH_OPEN parameters,
// which the graph manager may keep reading until CLOSE.
const (
	bufferSize = 28672
	openOffset = 8192
)

var (
	txSlots   = [8]int{0, 1024, 2048, 3072, 12288, 13312, 14336, 15360}
	txMeta    = [8]int{4096, 4352, 4608, 4864, 16384, 16640, 16896, 17152}
	rxSlots   = [8]int{5120, 6144, 18432, 19456, 20480, 21504, 22528, 23552}
	rxMeta    = [8]int{7168, 7680, 17408, 17920, 24576, 25088, 25600, 26112}
	rxMetaLen = 512
)

// Graph is an open voice graph bound to one subscription's call.
type Graph struct {
	ch     *Channel
	buf    *Buffer
	ids    IDs
	handle uint32 // the DSP's name for the mapped buffer
	opened bool
	Log    func(format string, args ...any)
}

func (g *Graph) logf(format string, args ...any) {
	if g.Log != nil {
		g.Log(format, args...)
	}
}

// IDs returns the graph's instance ids.
func (g *Graph) IDs() IDs { return g.ids }

// OpenGraph claims the channel, shares a buffer and opens the graph for the
// call of the subscription with this voice system id. Open it before the
// call is answered or dialled. On any error everything is undone.
func OpenGraph(vsid uint32, log func(string, ...any)) (*Graph, error) {
	var r [4]byte
	if _, err := rand.Read(r[:]); err != nil {
		return nil, err
	}
	ids, err := NewIDs(ownedLow | (u32(r[:])&0xFFFFF)<<4 | 1)
	if err != nil {
		return nil, err
	}
	body, err := OpenPayload(ids, vsid)
	if err != nil {
		return nil, err
	}
	g := &Graph{ids: ids, Log: log}
	if g.ch, err = OpenChannel(); err != nil {
		return nil, err
	}
	if err = g.open(body); err != nil {
		return nil, withCleanup(err, g.Close())
	}
	return g, nil
}

func (g *Graph) open(body []byte) error {
	p, err := g.ch.call(PortAPM, OpGetState, nil)
	if err != nil {
		return err
	}
	if p.Opcode != OpStateReply || len(p.Payload) != 4 || u32(p.Payload) != 1 {
		return errors.New("the audio DSP is not ready")
	}
	if g.buf, err = NewBuffer(bufferSize); err != nil {
		return err
	}
	if err = g.buf.Write(openOffset, body); err != nil {
		return err
	}
	if err = g.buf.Share(); err != nil {
		return err
	}
	// one region from the 4K pool: address, size
	p, err = g.ch.call(PortAPM, OpMap, cat([]byte{3, 0, 1, 0}, words(0, g.buf.Physical, 0, uint32(g.buf.Size()))))
	if err != nil {
		return err
	}
	if p.Opcode != OpMapReply || len(p.Payload) != 4 || u32(p.Payload) == 0 {
		if e := Result(p, OpMap); e != nil {
			return e
		}
		return errors.New("unexpected reply to the buffer mapping")
	}
	g.handle = u32(p.Payload)
	g.opened = true // from here on CLOSE is owed, whatever the reply
	err = g.ch.Command(OpOpen, words(g.buf.Physical+openOffset, 0, g.handle, uint32(len(body))))
	if back, rerr := g.buf.Read(openOffset, len(body)); rerr == nil {
		if errs, perr := ParamErrors(back); perr == nil {
			for i, e := range errs {
				if e != 0 {
					g.logf("graph parameter %d refused: error %d", i, e)
					if err == nil {
						err = fmt.Errorf("the DSP refused graph parameter %d: error %d", i, e)
					}
				}
			}
		}
	}
	if err != nil {
		var rej *Rejected
		if errors.As(err, &rej) {
			g.opened = false // a refused OPEN left nothing to close
		}
		return err
	}
	// The voice manager hears of the new graph asynchronously.
	time.Sleep(time.Second)
	if err = g.ch.Command(OpSetCfg, FrameDuration(g.ids)); err != nil {
		return err
	}
	for _, pair := range [][2]uint32{{g.ids.TxMailbox, g.ids.TxRAT}, {g.ids.RxMailbox, g.ids.RxRAT}} {
		p, err := g.ch.call(pair[0], OpGetCfg, PeerQuery(pair[0]))
		if err != nil {
			return err
		}
		peer, err := PeerReply(p, pair[0])
		if err != nil {
			return err
		}
		if peer != pair[1] {
			return fmt.Errorf("mailbox %#x is linked to %#x, not to its timer", pair[0], peer)
		}
	}
	g.logf("voice graph open: ids from %#x, buffer at %#x", g.ids.TxStream, g.buf.Physical)
	return nil
}

// ErrDirty means the DSP did not confirm that it let go of the graph or of
// the buffer. The pages stay with the kernel module and no new graph may be
// opened until the router restarts.
var ErrDirty = errors.New("the audio DSP did not confirm the cleanup; restart the router before the next call")

// errClosed is a graph used after Close: it has no channel and no buffer.
var errClosed = errors.New("the voice graph is closed")

// withCleanup adds the error of the cleanup after a failed open; both stay
// visible to errors.Is, ErrDirty above all.
func withCleanup(err, cerr error) error {
	if cerr == nil {
		return err
	}
	return fmt.Errorf("%w; and the cleanup failed: %w", err, cerr)
}

// Close closes the graph, unmaps and takes back the buffer and releases the
// channel, in that order; each step runs only if the one before it was
// confirmed.
func (g *Graph) Close() error {
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	clean := true
	if g.opened {
		if err := g.ch.Command(OpClose, SubgraphList(g.ids)); err != nil {
			g.logf("close: %v", err)
			clean = false
		}
		g.opened = false
	}
	if g.handle != 0 && clean {
		if err := g.ch.Command(OpUnmap, words(g.handle)); err != nil {
			g.logf("unmap: %v", err)
			clean = false
		}
		g.handle = 0
	}
	if g.buf != nil {
		if clean {
			if err := g.buf.Unshare(); err != nil {
				g.logf("%v", err)
				clean = false
			}
		}
		g.buf.Close()
		g.buf = nil
	}
	if !clean {
		note(ErrDirty)
	}
	if g.ch != nil {
		note(g.ch.Close())
		g.ch = nil
	}
	return first
}
