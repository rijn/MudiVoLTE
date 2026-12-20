package dspvoice

import (
	"encoding/binary"
	"fmt"
)

// Voice system ids of the two subscriptions; the graph is bound to the
// modem's call by carrying one of them in its subgraphs.
const (
	VSIDSim1 = 0x11C05000
	VSIDSim2 = 0x11DC5000
)

// Module types.
const (
	modWrite     = 0x07001000 // PCM from this process
	modRead      = 0x07001001 // PCM to this process
	modEncoder   = 0x07001008
	modDecoder   = 0x07001009
	modRAT       = 0x07001041 // rate-adapted timer
	modMailboxTx = 0x07001056
	modMailboxRx = 0x07001057
	mod1xRx      = 0x07001074
	modCTMRx     = 0x07001088
	modCTMTx     = 0x07001089
	modLTETx     = 0x07001095
	modLTERx     = 0x07001096
)

// IDs are the instance ids of one graph. They are 23 consecutive numbers in
// the range this process owns, so nothing here can address a module of the
// modem's own graphs.
type IDs struct {
	TxStream, TxContainer, Write, Read uint32
	TxMailboxSG, RxMailboxSG           uint32
	RxStream, RxContainer              uint32
	Encoder, Decoder                   uint32
	TxMailbox, RxMailbox               uint32
	CTMTx, LTETx, LTERx, CTMRx, OneXRx uint32
	TxRAT, RxRAT                       uint32
	TxPPSG, RxPPSG                     uint32
	TxPPContainer, RxPPContainer       uint32
}

const (
	ownedLow  = 0x7D000000
	ownedHigh = 0x7DFFFFFF
	idCount   = 23
)

// NewIDs lays the ids out from base.
func NewIDs(base uint32) (IDs, error) {
	if base < ownedLow || base > ownedHigh-idCount+1 {
		return IDs{}, fmt.Errorf("graph ids from %#x leave the owned range", base)
	}
	b := base
	return IDs{
		TxStream: b, TxContainer: b + 1, Write: b + 2, Read: b + 3,
		TxMailboxSG: b + 4, RxMailboxSG: b + 5,
		RxStream: b + 6, RxContainer: b + 7,
		Encoder: b + 8, Decoder: b + 9,
		TxMailbox: b + 10, RxMailbox: b + 11,
		CTMTx: b + 12, LTETx: b + 13, LTERx: b + 14, CTMRx: b + 15, OneXRx: b + 16,
		TxRAT: b + 17, RxRAT: b + 18,
		TxPPSG: b + 19, RxPPSG: b + 20,
		TxPPContainer: b + 21, RxPPContainer: b + 22,
	}, nil
}

type module struct{ kind, id uint32 }

type group struct {
	sg, dir, container uint32
	mods               []module
	tags               []module // stream tag, module instance
}

// OpenPayload is the parameter list of GRAPH_OPEN. It is longer than a
// packet, so it is written to the shared buffer and opened from there.
//
// The uplink is write endpoint, timer, text-telephone modules, encoder and
// the mailbox to the vocoder; the downlink mirrors it. The endpoints and
// timers sit in their own containers, apart from the codec chain.
func OpenPayload(ids IDs, vsid uint32) ([]byte, error) {
	if vsid != VSIDSim1 && vsid != VSIDSim2 {
		return nil, fmt.Errorf("unknown voice system id %#x", vsid)
	}
	tx := []module{{modWrite, ids.Write}, {modRAT, ids.TxRAT}, {modCTMTx, ids.CTMTx}, {modLTETx, ids.LTETx}, {modEncoder, ids.Encoder}}
	rx := []module{{modDecoder, ids.Decoder}, {modLTERx, ids.LTERx}, {modCTMRx, ids.CTMRx}, {mod1xRx, ids.OneXRx}, {modRAT, ids.RxRAT}, {modRead, ids.Read}}
	groups := []group{
		{ids.TxPPSG, 1, ids.TxPPContainer, tx[:2], nil},
		{ids.TxStream, 1, ids.TxContainer, tx[2:],
			[]module{{0x08001177, ids.Encoder}, {0x080011E1, ids.CTMTx}, {0x0800117A, ids.LTETx}}},
		{ids.TxMailboxSG, 1, ids.TxContainer, []module{{modMailboxTx, ids.TxMailbox}},
			[]module{{0x08001178, ids.TxMailbox}}},
		{ids.RxMailboxSG, 2, ids.RxContainer, []module{{modMailboxRx, ids.RxMailbox}},
			[]module{{0x0800117C, ids.RxMailbox}}},
		{ids.RxStream, 2, ids.RxContainer, rx[:4],
			[]module{{0x0800117B, ids.Decoder}, {0x0800117E, ids.LTERx}, {0x080011E2, ids.CTMRx}, {0x080011E3, ids.OneXRx}}},
		{ids.RxPPSG, 2, ids.RxPPContainer, rx[4:], nil},
	}

	// Subgraphs: performance mode, direction, scenario "voice call", and the
	// voice system id that ties the subgraph to the modem's call.
	sgs := words(uint32(len(groups)))
	for _, g := range groups {
		sgs = cat(sgs, words(g.sg, 4),
			prop(0x0800100E, words(2)), prop(0x0800100F, words(g.dir)),
			prop(0x08001010, words(3)), prop(0x080010CC, words(vsid)))
	}

	type container struct{ id, position uint32 }
	containers := []container{{ids.TxContainer, 1}, {ids.RxContainer, 1}, {ids.TxPPContainer, 2}, {ids.RxPPContainer, 2}}
	conts := words(uint32(len(containers)))
	for _, c := range containers {
		conts = cat(conts, words(c.id, 4),
			prop(0x08001011, words(1, 0x0B001001)), prop(0x08001012, words(c.position)),
			prop(0x08001013, words(16384)), prop(0x08001014, words(0xFFFFFFFF)))
	}

	mods := words(uint32(len(groups)))
	for _, g := range groups {
		mods = cat(mods, words(g.sg, g.container, uint32(len(g.mods))))
		for _, m := range g.mods {
			mods = cat(mods, words(m.kind, m.id))
		}
	}

	// Ports: every module has one input and one output; the mailboxes end
	// the chains.
	ports := words(uint32(len(tx) + len(rx) + 2))
	for _, m := range append(append([]module{}, tx...), rx...) {
		ports = cat(ports, words(m.id, 1), prop(0x08001015, words(1, 1)))
	}
	ports = cat(ports, words(ids.TxMailbox, 1), prop(0x08001015, words(1, 0)),
		words(ids.RxMailbox, 1), prop(0x08001015, words(0, 1)))

	chainTx := append(instances(tx), ids.TxMailbox)
	chainRx := append([]uint32{ids.RxMailbox}, instances(rx)...)
	links := words(uint32(len(chainTx) - 1 + len(chainRx) - 1))
	for _, chain := range [][]uint32{chainTx, chainRx} {
		for i := 0; i+1 < len(chain); i++ {
			links = cat(links, words(chain[i], 1, chain[i+1], 2))
		}
	}

	// Control links: each timer is the peer its mailbox takes timing from.
	controls := words(2)
	for _, pair := range [][2]uint32{{ids.TxRAT, ids.TxMailbox}, {ids.RxRAT, ids.RxMailbox}} {
		controls = cat(controls, words(pair[0], 0x80000001, pair[1], 0x80000001, 1),
			prop(0x08001062, words(1, 0x08001089)))
	}

	// Stream tags tell the voice manager which module plays which part.
	var tagged []group
	for _, g := range groups {
		if len(g.tags) > 0 {
			tagged = append(tagged, g)
		}
	}
	tags := words(uint32(len(tagged)))
	for _, g := range tagged {
		list := words(uint32(len(g.tags)))
		for _, t := range g.tags {
			list = cat(list, words(t.kind, t.id))
		}
		tags = cat(tags, words(g.sg, 1), prop(0x080011B2, list))
	}

	out := cat(
		param(PortAPM, 0x08001001, sgs), param(PortAPM, 0x08001000, conts),
		param(PortAPM, 0x08001002, mods), param(PortAPM, 0x08001003, ports),
		param(PortAPM, 0x08001004, links), param(PortAPM, 0x08001061, controls),
		param(PortVCPM, 0x08001162, tags))
	if len(out) > 4096 {
		return nil, fmt.Errorf("graph of %d bytes does not fit its page", len(out))
	}
	return out, nil
}

// OpenParams is how many parameters OpenPayload carries.
const OpenParams = 7

func instances(mods []module) []uint32 {
	out := make([]uint32, len(mods))
	for i, m := range mods {
		out[i] = m.id
	}
	return out
}

// SubgraphList names all subgraphs of the graph: the payload of PREPARE,
// START, STOP and CLOSE.
func SubgraphList(ids IDs) []byte {
	list := []uint32{ids.TxStream, ids.TxMailboxSG, ids.RxMailboxSG, ids.RxStream, ids.TxPPSG, ids.RxPPSG}
	return inBand(param(PortAPM, 0x08001005, words(append([]uint32{uint32(len(list))}, list...)...)))
}

// FrameDuration sets both timers to 20 ms frames; sent right after OPEN.
func FrameDuration(ids IDs) []byte {
	return inBand(cat(param(ids.TxRAT, 0x0A00104E, words(20000)), param(ids.RxRAT, 0x0A00104E, words(20000))))
}

// PeerQuery asks a mailbox which timer it is linked to. The reply names the
// timer's instance id.
func PeerQuery(mailbox uint32) []byte {
	return inBand(param(mailbox, 0x08001085, words(0)))
}

// PeerReply reads the reply to PeerQuery.
func PeerReply(p Packet, mailbox uint32) (uint32, error) {
	if p.Opcode != OpGetCfgReply || len(p.Payload) < 24 {
		return 0, fmt.Errorf("unexpected reply %#x to the peer query", p.Opcode)
	}
	w := make([]uint32, 6)
	for i := range w {
		w[i] = binary.LittleEndian.Uint32(p.Payload[4*i:])
	}
	if w[0] != 0 || w[1] != mailbox || w[2] != 0x08001085 || w[3] != 4 || w[4] != 0 {
		return 0, fmt.Errorf("peer query failed: status %d, error %d", w[0], w[4])
	}
	return w[5], nil
}

func checkRate(rate int) error {
	if rate != 8000 && rate != 16000 {
		return fmt.Errorf("PCM rate %d Hz: the call's codecs run at 8000 or 16000", rate)
	}
	return nil
}

// TimerFormat sets both timers to mono 16-bit PCM at the codec's rate.
func TimerFormat(ids IDs, rate int) ([]byte, error) {
	if err := checkRate(rate); err != nil {
		return nil, err
	}
	body := make([]byte, 20)
	binary.LittleEndian.PutUint32(body, uint32(rate))
	binary.LittleEndian.PutUint16(body[4:], 16) // bits per sample
	binary.LittleEndian.PutUint16(body[6:], 15) // Q format
	binary.LittleEndian.PutUint32(body[8:], 1)  // signed
	binary.LittleEndian.PutUint32(body[12:], 1) // channels
	binary.LittleEndian.PutUint16(body[16:], 3) // front centre
	return inBand(cat(param(ids.TxRAT, 0x080010D0, body), param(ids.RxRAT, 0x080010D0, body))), nil
}

// WriteFormat tells the write endpoint what PCM it will be given.
func WriteFormat(ids IDs, rate int) ([]byte, error) {
	if err := checkRate(rate); err != nil {
		return nil, err
	}
	body := make([]byte, 20)
	binary.LittleEndian.PutUint32(body, uint32(rate))
	binary.LittleEndian.PutUint16(body[4:], 16) // bit width
	body[6], body[7] = 1, 2                     // alignment, sample word size in bytes
	binary.LittleEndian.PutUint16(body[8:], 16) // bits per sample
	binary.LittleEndian.PutUint16(body[10:], 15)
	binary.LittleEndian.PutUint16(body[12:], 1) // little endian
	binary.LittleEndian.PutUint16(body[14:], 1) // channels
	body[16] = 3                                // front centre
	return inBand(param(ids.Write, 0x0800100C, cat(words(1, 0x09001011, 17), body))), nil
}
