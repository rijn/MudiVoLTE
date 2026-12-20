package dspvoice

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// The vectors are the bytes of a session that carried a call both ways on a
// GL-E5800 (firmware 4.10.4, RG650V-EU).
type vectors struct {
	SG            uint32  `json:"sg"`
	OpenSim1      string  `json:"open_sim1"`
	OpenSim2      string  `json:"open_sim2"`
	GraphList     string  `json:"graph_list"`
	FrameDuration string  `json:"frame_duration"`
	Rat8          string  `json:"rat_format_8000"`
	Rat16         string  `json:"rat_format_16000"`
	Wr8           string  `json:"wr_format_8000"`
	Wr16          string  `json:"wr_format_16000"`
	Packet        string  `json:"packet"`
	PeerQuery     string  `json:"peer_query"`
	TTR           string  `json:"ttr_metadata"`
	FirstRaw      [][]any `json:"first_delivery"`
	NextRaw       [][]any `json:"next_delivery"`
}

func load(t *testing.T) (vectors, IDs) {
	t.Helper()
	raw, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	ids, err := NewIDs(v.SG)
	if err != nil {
		t.Fatal(err)
	}
	return v, ids
}

func same(t *testing.T, name string, got []byte, want string) {
	t.Helper()
	w, err := hex.DecodeString(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, w) {
		t.Errorf("%s differs:\n got %x\nwant %x", name, got, w)
	}
}

func TestGraphBytes(t *testing.T) {
	v, ids := load(t)
	for vsid, want := range map[uint32]string{VSIDSim1: v.OpenSim1, VSIDSim2: v.OpenSim2} {
		got, err := OpenPayload(ids, vsid)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "open", got, want)
		errs, err := ParamErrors(got)
		if err != nil || len(errs) != OpenParams {
			t.Errorf("open has %d parameters (%v), want %d", len(errs), err, OpenParams)
		}
	}
	if _, err := OpenPayload(ids, 0x10C01000); err == nil {
		t.Error("an unknown voice system id was accepted")
	}
	same(t, "subgraph list", SubgraphList(ids), v.GraphList)
	same(t, "frame duration", FrameDuration(ids), v.FrameDuration)
	same(t, "peer query", PeerQuery(ids.TxMailbox), v.PeerQuery)
	for rate, want := range map[int][2]string{8000: {v.Rat8, v.Wr8}, 16000: {v.Rat16, v.Wr16}} {
		rat, err := TimerFormat(ids, rate)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "timer format", rat, want[0])
		wr, err := WriteFormat(ids, rate)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "write format", wr, want[1])
	}
	if _, err := TimerFormat(ids, 48000); err == nil {
		t.Error("48000 Hz was accepted")
	}
}

func TestIDsStayInOwnedRange(t *testing.T) {
	for _, base := range []uint32{0x7CFFFFFF, 0x7DFFFFEA, 0x7E000000, 1} {
		if _, err := NewIDs(base); err == nil {
			t.Errorf("base %#x was accepted", base)
		}
	}
	ids, err := NewIDs(0x7DFFFFE9)
	if err != nil || ids.RxPPContainer != 0x7DFFFFFF {
		t.Errorf("last usable base: %v, last id %#x", err, ids.RxPPContainer)
	}
}

func TestPacket(t *testing.T) {
	v, _ := load(t)
	got, err := Encode(0x7C601234, PortAPM, 0xDEADBEEF, OpOpen, words(0x88B02000, 0, 0x44348648, 1632))
	if err != nil {
		t.Fatal(err)
	}
	same(t, "packet", got, v.Packet)
	if _, err := Encode(1, 1, 1, OpOpen, make([]byte, MaxPacket)); err == nil {
		t.Error("an oversized packet was built")
	}

	// A reply travels the other way: swap the domains and address our port.
	reply, _ := Encode(PortAPM, 0x7C601234, 0xDEADBEEF, OpResult, words(OpOpen, 0))
	copy(reply[4:], words(domainApps|domainModem<<8))
	p, err := Decode(reply, 0x7C601234)
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != PortAPM || p.Token != 0xDEADBEEF || Result(p, OpOpen) != nil {
		t.Errorf("reply decoded as %+v", p)
	}
	if _, err := Decode(reply, 0x7C609999); err == nil {
		t.Error("a packet for another port was accepted")
	}
	if _, err := Decode(reply[:len(reply)-1], 0x7C601234); err == nil {
		t.Error("a truncated packet was accepted")
	}
	copy(reply[headerLen:], words(OpOpen, 2))
	p, _ = Decode(reply, 0x7C601234)
	var rej *Rejected
	if err := Result(p, OpOpen); err == nil || !asRejected(err, &rej) || rej.Status != 2 {
		t.Errorf("a refusal read as %v", err)
	}
	if err := Result(p, OpClose); err == nil {
		t.Error("a reply to another command was accepted")
	}
}

func asRejected(err error, out **Rejected) bool {
	r, ok := err.(*Rejected)
	*out = r
	return ok
}

func num(t *testing.T, x any) uint64 {
	t.Helper()
	f, ok := x.(float64)
	if !ok {
		t.Fatalf("not a number: %v", x)
	}
	return uint64(f)
}

func TestSchedule(t *testing.T) {
	v, _ := load(t)
	md, err := Metadata(297921174, 7)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "metadata", md, v.TTR)
	if _, err := Metadata(0, 7); err == nil {
		t.Error("metadata without a time was built")
	}
	for _, c := range v.FirstRaw {
		want := c[2].([]any)
		delivery, grid, err := FirstDelivery(num(t, c[0]), uint32(num(t, c[1])))
		if err != nil || delivery != num(t, want[0]) || grid != num(t, want[1]) {
			t.Errorf("first delivery at %v: %d on grid %d (%v), want %v", c[0], delivery, grid, err, want)
		}
	}
	if _, _, err := FirstDelivery(5_000_000_000, uint32((5_000_000_000+5_000_000)&0xffffffff)); err == nil {
		t.Error("a reference in the future was accepted")
	}
	for _, c := range v.NextRaw {
		want := c[2].([]any)
		place, delivery, skipped := NextDelivery(297921174, num(t, c[0]), num(t, c[1]))
		if place != num(t, want[0]) || delivery != num(t, want[1]) || skipped != num(t, want[2]) {
			t.Errorf("frame %v at %v: place %d, %d, skipped %d, want %v", c[0], c[1], place, delivery, skipped, want)
		}
	}
}

func TestTracking(t *testing.T) {
	_, ids := load(t)
	event := func(consumer, status uint32) Packet {
		return Packet{Source: ids.Write, Opcode: OpTracking,
			Payload: words(ttrID, ids.Write, consumer, 1, 42, 0, status)}
	}
	got, err := ParseTracking(event(ids.TxMailbox, 1), ids)
	if err != nil || !got.Delivered || got.Token != 42 {
		t.Errorf("a delivered frame read as %+v, %v", got, err)
	}
	if got, _ := ParseTracking(event(0x7C601234, 1), ids); got.Delivered {
		t.Error("a frame returned to the client counted as delivered")
	}
	p := event(ids.TxMailbox, 1)
	p.Source = ids.Read
	if _, err := ParseTracking(p, ids); err == nil {
		t.Error("an event from another module was accepted")
	}
}
