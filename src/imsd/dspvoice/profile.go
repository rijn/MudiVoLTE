package dspvoice

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// The codec of the modem's call and the phase of its 20 ms frames are told
// only in debug messages of the modem's voice services. The ids of those
// messages belong to one modem firmware: a Profile holds them, and the
// firmware is recognised by the hash of its message catalogue.

// Catalogue is the modem firmware's message catalogue on the router.
const Catalogue = "/firmware/image/pinnacles/qdsp6m.qdb"

// Profile is the message ids of one modem firmware.
type Profile struct {
	Name  string
	Media uint32 // one argument: the codec
	// Timing with the voice system id: session, vsid, mode, tx, rx, cycle in us.
	Scoped []uint32
	// Timing without it: tx, rx, mode, cycle in ms, ...; the value is the
	// argument count.
	Unscoped map[uint32]int
}

var profiles = map[string]Profile{
	"9298e9a9ddf00b5968cd4316b71786ee7735f2bbaf4067bf1cb0aa749fbe2450": {
		Name: "RG650V-EU", Media: 0xd9eea68c,
		Scoped:   []uint32{0xd9eece2c, 0xd9eecf80, 0xd9eed0f4, 0xda899530, 0xda8996b4},
		Unscoped: map[uint32]int{0xd9eea3f8: 4, 0xd9eea2e4: 6, 0xd9eea47c: 6},
	},
	"6720e8065dc2a10142dc4699bd55869ebec1d55b33e1bdb856b24619eb4de2c9": {
		Name: "RG650V-NA", Media: 0xd9cd8264,
		Scoped:   []uint32{0xd9cdaa04, 0xd9cdab58, 0xd9cdaccc, 0xda5f4fec, 0xda5f5170},
		Unscoped: map[uint32]int{0xd9cd7fd0: 4, 0xd9cd7ebc: 6, 0xd9cd8054: 6},
	},
}

// ProfileFor recognises the modem firmware by its catalogue file.
func ProfileFor(path string) (Profile, error) {
	f, err := os.Open(path)
	if err != nil {
		return Profile{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return Profile{}, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	p, ok := profiles[sum]
	if !ok {
		return Profile{}, fmt.Errorf("modem firmware with catalogue %s… is not known", sum[:12])
	}
	return p, nil
}

// IDs lists every message the profile reads.
func (p Profile) IDs() []uint32 {
	out := append([]uint32{p.Media}, p.Scoped...)
	for id := range p.Unscoped {
		out = append(out, id)
	}
	return out
}

// Codec reads the codec message: the PCM rate of the call's codec, or 0 for
// a codec this code does not carry.
func (p Profile) Codec(id uint32, args []uint64) (name string, rate int, ok bool) {
	if id != p.Media || len(args) != 1 {
		return "", 0, false
	}
	switch args[0] {
	case 0x10FC6:
		return "AMR-NB", 8000, true
	case 0x10FC7:
		return "AMR-WB", 16000, true
	}
	return fmt.Sprintf("%#x", args[0]), 0, true
}

// Timing is where the vocoder's 20 ms frames lie: the low halves of a frame
// time in each direction, on the clock of ClockUs.
type Timing struct {
	TxRef, RxRef uint32
	Scoped       bool // the message named this call's voice system id
}

// Timing reads a timing message. Only software-paced 20 ms framing is
// accepted, and a scoped message only for this vsid.
func (p Profile) Timing(id uint32, args []uint64, vsid uint32) (Timing, bool) {
	var mode, tx, rx, cycleUs uint64
	scoped := false
	for _, s := range p.Scoped {
		scoped = scoped || s == id
	}
	switch {
	case scoped:
		if len(args) != 6 || args[1] != uint64(vsid) {
			return Timing{}, false
		}
		mode, tx, rx, cycleUs = args[2], args[3], args[4], args[5]
	case p.Unscoped[id] != 0 && len(args) == p.Unscoped[id]:
		tx, rx, mode, cycleUs = args[0], args[1], args[2], args[3]*1000
	default:
		return Timing{}, false
	}
	if mode != 0 || cycleUs != 20000 || tx == 0 || rx == 0 || tx > 0xFFFFFFFF || rx > 0xFFFFFFFF {
		return Timing{}, false
	}
	return Timing{TxRef: uint32(tx), RxRef: uint32(rx), Scoped: scoped}, true
}
