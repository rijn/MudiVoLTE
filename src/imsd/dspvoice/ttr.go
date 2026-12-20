package dspvoice

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Uplink frames carry the time the vocoder is to take them ("time to
// render"), on the DSP's own 20 ms grid. The grid comes from the modem's
// timing message; the clock is the CPU's virtual counter in microseconds.

const (
	frameUs = 20000
	leadUs  = 60000 // how far ahead of the clock a frame is scheduled

	ttrID = 0x0A00103C
	// MetadataLen is the size of one frame's metadata record.
	MetadataLen = 40
)

// Metadata is the record written next to an uplink frame. token comes back
// in the tracking event for that frame.
func Metadata(deliveryUs uint64, token uint32) ([]byte, error) {
	if deliveryUs == 0 || token == 0 {
		return nil, errors.New("metadata needs a delivery time and a token")
	}
	b := make([]byte, MetadataLen)
	// header: id, flags (tied to the buffer, report consume or drop, client),
	// offset, token, reserved, payload size
	copy(b, words(ttrID, 0x14, 0, token, 0, 16))
	binary.LittleEndian.PutUint64(b[24:], deliveryUs)
	return b, nil
}

// FirstDelivery places the first frame: the earliest point of the grid that
// is at least leadUs ahead of now. reference is the low half of the grid
// time from the modem's timing message.
func FirstDelivery(nowUs uint64, reference uint32) (delivery, grid uint64, err error) {
	delta := int64(int32(reference - uint32(nowUs)))
	grid = uint64(int64(nowUs) + delta)
	age := int64(nowUs) - int64(grid)
	if age < 0 || age > 60_000_000 {
		return 0, 0, fmt.Errorf("timing reference is %d us away from the clock", age)
	}
	steps := (nowUs + leadUs - grid + frameUs - 1) / frameUs
	return grid + steps*frameUs, grid, nil
}

// NextDelivery gives frame its place on the grid. When the clock has come
// within one frame of it, the stream jumps ahead to restore the lead;
// skipped is how many places were left out.
func NextDelivery(firstUs uint64, frame uint64, nowUs uint64) (place, deliveryUs, skipped uint64) {
	deliveryUs = firstUs + frame*frameUs
	if int64(deliveryUs)-int64(nowUs) >= frameUs {
		return frame, deliveryUs, 0
	}
	place = frame
	if next := (nowUs + leadUs - firstUs + frameUs - 1) / frameUs; next > place {
		place = next
	}
	return place, firstUs + place*frameUs, place - frame
}

// Tracking is what the DSP reports about one frame's metadata.
type Tracking struct {
	Token     uint32
	Consumer  uint32
	Delivered bool
}

// ParseTracking reads a tracking event from the write endpoint.
func ParseTracking(p Packet, ids IDs) (Tracking, error) {
	if p.Opcode != OpTracking || len(p.Payload) != 28 {
		return Tracking{}, errors.New("not a tracking event")
	}
	w := make([]uint32, 7)
	for i := range w {
		w[i] = binary.LittleEndian.Uint32(p.Payload[4*i:])
	}
	if w[0] != ttrID || w[1] != ids.Write || p.Source != ids.Write {
		return Tracking{}, fmt.Errorf("tracking event for metadata %#x from %#x", w[0], w[1])
	}
	// Delivered: the uplink mailbox took the frame. Anything else (another
	// consumer, as when the frame is cancelled at the end) is a drop.
	return Tracking{Token: w[4], Consumer: w[2], Delivered: w[6] == 1 && w[2] == ids.TxMailbox}, nil
}
