// Package dspvoice talks to the modem's audio DSP: it builds a voice graph
// that belongs to this process, binds it to the modem's own call and moves
// 20 ms PCM frames in both directions. This file is the wire format: GPR
// packets and the parameter lists of the graph manager.
package dspvoice

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// GPR addressing: this process is a client in the application domain, the
// graph manager and the modules live in the modem domain.
const (
	domainModem = 2
	domainApps  = 3

	// PortAPM is the graph manager; PortVCPM takes the stream tags.
	PortAPM  = 1
	PortVCPM = 4

	headerLen = 24
	// MaxPacket is the largest packet the channel carries; anything longer
	// goes through the shared buffer.
	MaxPacket = 512
)

// Opcodes.
const (
	OpOpen     = 0x01001000
	OpPrepare  = 0x01001001
	OpStart    = 0x01001002
	OpStop     = 0x01001003
	OpClose    = 0x01001004
	OpSetCfg   = 0x01001006
	OpGetCfg   = 0x01001007
	OpMap      = 0x0100100C
	OpUnmap    = 0x0100100D
	OpGetState = 0x01001021

	OpGetCfgReply = 0x02001000
	OpMapReply    = 0x02001001
	OpResult      = 0x02001005 // <opcode><status>
	OpStateReply  = 0x02001007

	OpWrite     = 0x0400100A
	OpRead      = 0x0400100B
	OpWriteDone = 0x05001004
	OpReadDone  = 0x05001005

	OpTracking = 0x0300100C // what became of a frame's metadata
)

func words(v ...uint32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], x)
	}
	return b
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// prop is one property of a subgraph, container or module: id, size, value.
func prop(id uint32, value []byte) []byte {
	return cat(words(id, uint32(len(value))), value)
}

// param is one parameter addressed to a module instance, padded to 8 bytes.
func param(instance, id uint32, data []byte) []byte {
	out := cat(words(instance, id, uint32(len(data)), 0), data)
	if pad := (8 - len(out)%8) % 8; pad > 0 {
		out = append(out, make([]byte, pad)...)
	}
	return out
}

// inBand wraps a parameter list sent inside the packet itself.
func inBand(params []byte) []byte {
	return cat(words(0, 0, 0, uint32(len(params))), params)
}

// Packet is a received GPR packet.
type Packet struct {
	Source  uint32
	Token   uint32
	Opcode  uint32
	Payload []byte
}

// Encode builds a packet from port to a module in the modem.
func Encode(port, dest, token, opcode uint32, payload []byte) ([]byte, error) {
	size := headerLen + len(payload)
	if size > MaxPacket {
		return nil, fmt.Errorf("packet of %d bytes exceeds the channel limit of %d", size, MaxPacket)
	}
	// version 0, header of 6 words, total size from bit 8 up
	head := words(uint32(size)<<8|headerLen/4<<4, domainModem|domainApps<<8, port, dest, token, opcode)
	return append(head, payload...), nil
}

// Decode checks that a packet is well formed and addressed to port.
func Decode(data []byte, port uint32) (Packet, error) {
	if len(data) < headerLen {
		return Packet{}, errors.New("short packet")
	}
	h := make([]uint32, 6)
	for i := range h {
		h[i] = binary.LittleEndian.Uint32(data[4*i:])
	}
	if h[0]&15 != 0 || h[0]>>4&15 != headerLen/4 || int(h[0]>>8) != len(data) {
		return Packet{}, errors.New("bad packet version or length")
	}
	if h[1]>>8&255 != domainModem || h[1]&255 != domainApps || h[3] != port {
		return Packet{}, errors.New("packet for another client")
	}
	return Packet{Source: h[2], Token: h[4], Opcode: h[5], Payload: data[headerLen:]}, nil
}

// Result reads the plain reply to a command: nil when the DSP accepted it.
func Result(p Packet, opcode uint32) error {
	if p.Opcode != OpResult || len(p.Payload) != 8 {
		return fmt.Errorf("unexpected reply %#x to %#x", p.Opcode, opcode)
	}
	if got := binary.LittleEndian.Uint32(p.Payload); got != opcode {
		return fmt.Errorf("reply to %#x, expected one to %#x", got, opcode)
	}
	if status := binary.LittleEndian.Uint32(p.Payload[4:]); status != 0 {
		return &Rejected{Opcode: opcode, Status: status}
	}
	return nil
}

// Rejected is a command the DSP refused.
type Rejected struct {
	Opcode, Status uint32
}

func (e *Rejected) Error() string {
	return fmt.Sprintf("DSP rejected %#x: status %d", e.Opcode, e.Status)
}

// ParamErrors reads the error word the graph manager writes next to every
// parameter of an out-of-band list; all zero means the whole list was taken.
func ParamErrors(list []byte) ([]uint32, error) {
	var out []uint32
	for off := 0; off < len(list); {
		if off+16 > len(list) {
			return nil, errors.New("truncated parameter header")
		}
		size := int(binary.LittleEndian.Uint32(list[off+8:]))
		end := off + 16 + (size+7)&^7
		if end > len(list) {
			return nil, errors.New("truncated parameter")
		}
		out = append(out, binary.LittleEndian.Uint32(list[off+12:]))
		off = end
	}
	return out, nil
}
