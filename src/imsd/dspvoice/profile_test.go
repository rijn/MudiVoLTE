package dspvoice

import "testing"

// Messages of a live AMR-WB call on an RG650V-EU.
func TestProfile(t *testing.T) {
	p := profiles["9298e9a9ddf00b5968cd4316b71786ee7735f2bbaf4067bf1cb0aa749fbe2450"]
	if name, rate, ok := p.Codec(p.Media, []uint64{0x10fc7}); !ok || rate != 16000 || name != "AMR-WB" {
		t.Errorf("codec: %s %d %v", name, rate, ok)
	}
	if _, rate, ok := p.Codec(p.Media, []uint64{0x10fc6}); !ok || rate != 8000 {
		t.Errorf("AMR-NB: %d %v", rate, ok)
	}
	if _, rate, ok := p.Codec(p.Media, []uint64{0x12345}); !ok || rate != 0 {
		t.Errorf("an unknown codec read as %d %v", rate, ok)
	}
	args := []uint64{0x30, VSIDSim1, 0, 296541174, 296560574, 20000}
	tm, ok := p.Timing(0xd9eecf80, args, VSIDSim1)
	if !ok || tm.TxRef != 296541174 || tm.RxRef != 296560574 || !tm.Scoped {
		t.Errorf("timing: %+v %v", tm, ok)
	}
	if _, ok := p.Timing(0xd9eecf80, args, VSIDSim2); ok {
		t.Error("timing of the other subscription was accepted")
	}
	args[5] = 10000
	if _, ok := p.Timing(0xd9eecf80, args, VSIDSim1); ok {
		t.Error("a 10 ms cycle was accepted")
	}
	tm, ok = p.Timing(0xd9eea3f8, []uint64{111, 222, 0, 20}, VSIDSim1)
	if !ok || tm.Scoped || tm.TxRef != 111 {
		t.Errorf("unscoped timing: %+v %v", tm, ok)
	}
	if _, ok := p.Timing(0x1234, args, VSIDSim1); ok {
		t.Error("an unknown message was accepted")
	}
	if len(p.IDs()) != 9 {
		t.Errorf("%d ids", len(p.IDs()))
	}
}
