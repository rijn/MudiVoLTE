package main

import (
	"context"
	"encoding/binary"
	"math"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// earlyCall is a network call that counts the audio it takes before the
// answer: none of the phone's voice may reach the network then.
type earlyCall struct {
	*fakeIMSCall
	answered   atomic.Bool
	preAnswer  atomic.Int32
	postAnswer atomic.Int32
}

func (c *earlyCall) WriteRTP(ctx context.Context, data []byte) error {
	if c.answered.Load() {
		c.postAnswer.Add(1)
	} else {
		c.preAnswer.Add(1)
	}
	return c.fakeIMSCall.WriteRTP(ctx, data)
}

// earlyDialer: the network authorizes early media (183 + P-Early-Media
// sendrecv, as the tested network does before "the number is not available") and sends a
// tone for a second before the callee answers.
type earlyDialer struct {
	mgr  *callManager
	call *earlyCall
}

func (d *earlyDialer) Dial(ctx context.Context, to string) (imsCall, error) {
	d.mgr.onIMSEvent(d.call, CallStateDialing)
	time.Sleep(100 * time.Millisecond)
	d.mgr.onIMSEvent(d.call, CallStateEarlyMedia)
	var seq uint16
	for i := 0; i < 50; i++ { // 1 s of a 440 Hz tone in A-law
		pkt := make([]byte, 12+160)
		pkt[0], pkt[1] = 0x80, 8
		binary.BigEndian.PutUint16(pkt[2:], seq)
		binary.BigEndian.PutUint32(pkt[4:], uint32(i)*160)
		for k := 0; k < 160; k++ {
			pkt[12+k] = alawEncode(int16(8000 * math.Sin(2*math.Pi*440*float64(i*160+k)/8000)))
		}
		seq++
		select {
		case d.call.loop <- pkt:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.call.answered.Store(true)
	return d.call, nil
}

func TestSIPOutgoingEarlyMedia(t *testing.T) {
	rig := newTestRig(t, &Config{}, true)
	fc := newFakeIMSCall("out-early", CallOutgoing)
	fc.media = NetMedia{Negotiated: true, Codec: "PCMA", PayloadType: 8, ClockRate: 8000}
	call := &earlyCall{fakeIMSCall: fc}
	rig.mgr.dialer = &earlyDialer{mgr: rig.mgr, call: call}
	ph := newTestPhone(t)
	if res, err := ph.register(rig.srvAddr, testPass); err != nil || res.StatusCode != 200 {
		t.Fatalf("registration: %v %v", res, err)
	}

	var early atomic.Int32 // RTP packets the phone got before the 200
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var once sync.Once
	heard := func(code int) {
		switch code {
		case 183:
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, 2048)
				for {
					select {
					case <-stop:
						return
					default:
					}
					_ = ph.rtp.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
					if _, _, err := ph.rtp.ReadFromUDP(buf); err == nil {
						early.Add(1)
					} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
						return
					}
				}
			}()
		case 200:
			once.Do(func() { close(stop) })
		}
	}
	dlg, codes, err := ph.callHearing(rig.srvAddr, "+447700900456", heard)
	once.Do(func() { close(stop) })
	wg.Wait()
	_ = ph.rtp.SetReadDeadline(time.Time{})
	if err != nil {
		t.Fatalf("outgoing: %v (codes %v)", err, codes)
	}
	if !containsInt(codes, 183) {
		t.Fatalf("no 183 with the early media to the phone: %v", codes)
	}
	if containsInt(codes, 180) {
		t.Errorf("a 180 besides the 183: the phone would play its own ringback over the network's: %v", codes)
	}
	if n := early.Load(); n < 20 {
		t.Fatalf("the phone got %d RTP packets of early media, want most of 50", n)
	}
	if n := call.preAnswer.Load(); n != 0 {
		t.Fatalf("%d packets of the phone's voice reached the network before the answer", n)
	}
	// After the answer the same bridge carries the call both ways.
	r := ph.talk(dlg.InviteResponse.Body(), 1500*time.Millisecond, -1)
	if r < 1500 || call.postAnswer.Load() == 0 {
		t.Fatalf("no audio after the answer: RMS %.0f, %d packets to the network", r, call.postAnswer.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := dlg.Bye(ctx); err != nil {
		t.Fatalf("BYE: %v", err)
	}
	waitFor(t, fc.hungup.Load, "the network call was not hung up after the phone's BYE")
	waitFor(t, func() bool { return rig.mgr.current() == nil }, "the line was not released")
}

// The network fails the call after its announcement (480 after 183): the
// phone gets the failure, the early bridge stops, the line is free.
func TestSIPOutgoingEarlyMediaThenFailure(t *testing.T) {
	rig := newTestRig(t, &Config{}, true)
	fc := newFakeIMSCall("out-early-fail", CallOutgoing)
	fc.media = NetMedia{Negotiated: true, Codec: "PCMA", PayloadType: 8, ClockRate: 8000}
	rig.mgr.dialer = dialerFunc(func(ctx context.Context, to string) (imsCall, error) {
		rig.mgr.onIMSEvent(fc, CallStateDialing)
		rig.mgr.onIMSEvent(fc, CallStateEarlyMedia)
		time.Sleep(300 * time.Millisecond)
		fc.close()
		return nil, &dialError{Code: 480, Reason: "Temporarily Unavailable"}
	})
	ph := newTestPhone(t)
	if res, err := ph.register(rig.srvAddr, testPass); err != nil || res.StatusCode != 200 {
		t.Fatalf("registration: %v %v", res, err)
	}
	_, codes, err := ph.call(rig.srvAddr, "+447700900456")
	if err == nil {
		t.Fatal("the call connected")
	}
	if !containsInt(codes, 183) || !containsInt(codes, 480) {
		t.Fatalf("codes %v, want 183 then 480", codes)
	}
	waitFor(t, func() bool { return rig.mgr.current() == nil }, "the line was not released")
}

type dialerFunc func(ctx context.Context, to string) (imsCall, error)

func (f dialerFunc) Dial(ctx context.Context, to string) (imsCall, error) { return f(ctx, to) }
