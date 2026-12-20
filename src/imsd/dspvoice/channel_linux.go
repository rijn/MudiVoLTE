package dspvoice

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The audio DSP is reached over the modem's "modem_apps" message channel.
// Nothing owns it on this router, so the generic character driver is bound
// to it for the length of a session and released afterwards.

const (
	rpmsgDevice = "/sys/bus/rpmsg/devices/4080000.remoteproc-mss:glink-edge.modem_apps.-1.-1"
	rpmsgDriver = "/sys/bus/rpmsg/drivers/rpmsg_chrdev"
	rpmsgNode   = "/dev/rpmsg0"
)

// Channel is the bound message channel and this process's GPR client on it.
type Channel struct {
	f       *os.File
	port    uint32
	waiting map[uint32]bool
	pending []Packet
	// Event gets packets that answer no command (tracking events). A false
	// return means the packet is unknown, which ends the session.
	Event func(Packet) bool
}

func override() string {
	b, _ := os.ReadFile(filepath.Join(rpmsgDevice, "driver_override"))
	return strings.TrimSpace(string(b))
}

func bound() bool {
	_, err := os.Stat(filepath.Join(rpmsgDevice, "driver"))
	return err == nil
}

// OpenChannel binds the channel and opens it. The caller must Close it.
func OpenChannel() (*Channel, error) {
	if o := override(); bound() || (o != "" && o != "(null)") {
		return nil, errors.New("the modem's audio channel already has an owner")
	}
	if err := os.WriteFile(filepath.Join(rpmsgDevice, "driver_override"), []byte("rpmsg_chrdev\n"), 0); err != nil {
		return nil, fmt.Errorf("claim the audio channel: %w", err)
	}
	if err := os.WriteFile(filepath.Join(rpmsgDriver, "bind"), []byte(filepath.Base(rpmsgDevice)+"\n"), 0); err != nil {
		release()
		return nil, fmt.Errorf("bind the audio channel: %w", err)
	}
	var f *os.File
	var err error
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if f, err = os.OpenFile(rpmsgNode, os.O_RDWR, 0); err == nil || time.Now().After(end) {
			break
		}
	}
	if err != nil {
		release()
		return nil, fmt.Errorf("open the audio channel: %w", err)
	}
	// The node must be the endpoint of this very channel, not of another one
	// bound to the same driver.
	if ep, e := filepath.EvalSymlinks("/sys/class/rpmsg/rpmsg0"); e != nil || !strings.Contains(ep, filepath.Base(rpmsgDevice)) {
		f.Close()
		release()
		return nil, errors.New(rpmsgNode + " belongs to another channel")
	}
	return &Channel{f: f, port: 0x7C600000 | uint32(os.Getpid()&0xFFFF), waiting: map[uint32]bool{}}, nil
}

// release unbinds the driver and clears the claim; it reports whether the
// channel is back to how it was found.
func release() bool {
	if bound() {
		os.WriteFile(filepath.Join(rpmsgDriver, "unbind"), []byte(filepath.Base(rpmsgDevice)+"\n"), 0)
	}
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if !bound() {
			if o := override(); o == "rpmsg_chrdev" {
				os.WriteFile(filepath.Join(rpmsgDevice, "driver_override"), []byte("\n"), 0)
			}
			if o := override(); o == "" || o == "(null)" {
				return true
			}
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// Close gives the channel back.
func (c *Channel) Close() error {
	c.f.Close()
	if !release() {
		return errors.New("the modem's audio channel was not released")
	}
	return nil
}

// Port is this client's GPR address.
func (c *Channel) Port() uint32 { return c.port }

// Send writes one command and returns its token.
func (c *Channel) Send(dest, opcode uint32, payload []byte) (uint32, error) {
	var token uint32
	for token == 0 || c.waiting[token] {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return 0, err
		}
		token = binary.LittleEndian.Uint32(b[:])
	}
	pkt, err := Encode(c.port, dest, token, opcode, payload)
	if err != nil {
		return 0, err
	}
	if n, err := c.f.Write(pkt); err != nil || n != len(pkt) {
		return 0, fmt.Errorf("write to the audio channel: %d of %d bytes: %w", n, len(pkt), err)
	}
	c.waiting[token] = true
	return token, nil
}

// receive reads one packet, waiting until deadline.
func (c *Channel) receive(deadline time.Time) error {
	if err := c.f.SetReadDeadline(deadline); err != nil {
		return err
	}
	buf := make([]byte, 4096)
	n, err := c.f.Read(buf)
	if err != nil {
		return err
	}
	p, err := Decode(buf[:n], c.port)
	if err != nil {
		return err
	}
	if p.Opcode == OpTracking || !c.waiting[p.Token] {
		if c.Event != nil && c.Event(p) {
			return nil
		}
		return fmt.Errorf("unexpected packet %#x from %#x", p.Opcode, p.Source)
	}
	c.pending = append(c.pending, p)
	return nil
}

// Wait returns the reply to the command with this token from source.
func (c *Channel) Wait(source, token uint32, timeout time.Duration) (Packet, error) {
	deadline := time.Now().Add(timeout)
	for {
		for i, p := range c.pending {
			if p.Source == source && p.Token == token {
				c.pending = append(c.pending[:i], c.pending[i+1:]...)
				delete(c.waiting, token)
				return p, nil
			}
		}
		if err := c.receive(deadline); err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return Packet{}, fmt.Errorf("no reply from %#x within %s", source, timeout)
			}
			return Packet{}, err
		}
	}
}

// Pump reads one packet if one arrives before until; replies are queued
// for Wait and Take, events go to Event.
func (c *Channel) Pump(until time.Time) error {
	err := c.receive(until)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return nil
	}
	return err
}

// Take removes and returns the queued replies that match.
func (c *Channel) Take(match func(Packet) bool) []Packet {
	var out, keep []Packet
	for _, p := range c.pending {
		if match(p) {
			delete(c.waiting, p.Token)
			out = append(out, p)
		} else {
			keep = append(keep, p)
		}
	}
	c.pending = keep
	return out
}

// Command sends to the graph manager and waits for a plain acceptance.
func (c *Channel) Command(opcode uint32, payload []byte) error {
	p, err := c.call(PortAPM, opcode, payload)
	if err != nil {
		return err
	}
	return Result(p, opcode)
}

func (c *Channel) call(dest, opcode uint32, payload []byte) (Packet, error) {
	token, err := c.Send(dest, opcode, payload)
	if err != nil {
		return Packet{}, err
	}
	return c.Wait(dest, token, 2*time.Second)
}
