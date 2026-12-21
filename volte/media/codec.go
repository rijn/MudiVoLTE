package media

import (
	"fmt"
	"strconv"
	"strings"
)

// Codec turns one packet's worth of PCM (mono s16 at SampleRate) into an RTP
// payload and back.
type Codec interface {
	Name() string
	SampleRate() int // also the RTP clock rate for our codecs
	Encode(pcm []int16) ([]byte, error)
	Decode(payload []byte) ([]int16, error)
}

// FrameCoder is an AMR speech codec working on storage-format frames
// (RFC 4867 §5.3), e.g. opencore-amrwb + vo-amrwbenc via cgo. A frame is
// 20 ms: 320 samples of AMR-WB, 160 of AMR.
type FrameCoder interface {
	EncodeFrame(pcm []int16, mode int) ([]byte, error) // samples → storage frame
	DecodeFrame(storage []byte) ([]int16, error)       // storage frame → samples
	Close()
}

// NewAMRWBCoder is set by a codec implementation package (see media/amrwb).
var NewAMRWBCoder func() (FrameCoder, error)

// NewAMRCoder is the same for AMR, the narrowband codec (see media/amrnb).
var NewAMRCoder func() (FrameCoder, error)

// Params selects the codec for a negotiated stream.
type Params struct {
	Name      string // AMR-WB, AMR, PCMA, PCMU
	ClockRate int
	Fmtp      string
	Ptime     int // ms; 0 → 20
}

func (p Params) fmtp(name string) (string, bool) {
	for _, kv := range strings.Split(p.Fmtp, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(kv), "=")
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// NewCodec builds the codec for p.
func NewCodec(p Params) (Codec, error) {
	ptime := p.Ptime
	if ptime == 0 {
		ptime = 20
	}
	switch strings.ToUpper(p.Name) {
	case "PCMA":
		return &g711{alaw: true, samples: 8 * ptime}, nil
	case "PCMU":
		return &g711{samples: 8 * ptime}, nil
	case "AMR-WB":
		return newAMR(p, amrWB, NewAMRWBCoder, "amrwb", ptime)
	case "AMR":
		return newAMR(p, amrNB, NewAMRCoder, "amrnb", ptime)
	}
	return nil, fmt.Errorf("unsupported codec %q", p.Name)
}

func newAMR(p Params, format amrFormat, coder func() (FrameCoder, error), pkg string, ptime int) (Codec, error) {
	if coder == nil {
		return nil, fmt.Errorf("%s codec not linked in (import github.com/xarvel/MudiVoLTE/volte/media/%s)", format.name, pkg)
	}
	fc, err := coder()
	if err != nil {
		return nil, err
	}
	c := &amrCodec{amrFormat: format, fc: fc, frames: max(ptime/20, 1), rate: 16000}
	if format.sid != FTSID {
		c.rate = 8000
	}
	if v, ok := p.fmtp("octet-align"); ok && v == "1" {
		c.octetAligned = true
	}
	// Send in the highest mode the peer allows (RFC 4867 §8.1 mode-set).
	top := int(format.sid) - 1
	c.mode, c.modes = top, 1<<(top+1)-1
	if v, ok := p.fmtp("mode-set"); ok {
		best, set := -1, 0
		for _, m := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(m)); err == nil && n >= 0 && n <= top {
				best, set = max(best, n), set|1<<n
			}
		}
		if best >= 0 {
			c.mode, c.modes = best, set
		}
	}
	return c, nil
}

type g711 struct {
	alaw    bool
	samples int
}

func (g *g711) Name() string {
	if g.alaw {
		return "PCMA"
	}
	return "PCMU"
}

func (g *g711) SampleRate() int { return 8000 }

func (g *g711) Encode(pcm []int16) ([]byte, error) {
	out := make([]byte, len(pcm))
	for i, s := range pcm {
		if g.alaw {
			out[i] = LinearToALaw(s)
		} else {
			out[i] = LinearToULaw(s)
		}
	}
	return out, nil
}

func (g *g711) Decode(p []byte) ([]int16, error) {
	out := make([]int16, len(p))
	for i, b := range p {
		if g.alaw {
			out[i] = ALawToLinear(b)
		} else {
			out[i] = ULawToLinear(b)
		}
	}
	return out, nil
}

type amrCodec struct {
	amrFormat
	fc           FrameCoder
	frames       int
	rate         int
	mode         int
	modes        int // bit n: mode n is allowed
	octetAligned bool
}

func (c *amrCodec) Name() string    { return c.name }
func (c *amrCodec) SampleRate() int { return c.rate }

func (c *amrCodec) Encode(pcm []int16) ([]byte, error) {
	n := c.rate / 50
	if len(pcm) != n*c.frames {
		return nil, fmt.Errorf("%s needs %d samples, got %d", c.name, n*c.frames, len(pcm))
	}
	frames := make([]Frame, c.frames)
	for i := range frames {
		st, err := c.fc.EncodeFrame(pcm[i*n:(i+1)*n], c.mode)
		if err != nil {
			return nil, err
		}
		if frames[i], err = c.fromStorage(st); err != nil {
			return nil, err
		}
	}
	return c.pack(frames, CMRNoPref, c.octetAligned)
}

func (c *amrCodec) Decode(p []byte) ([]int16, error) {
	frames, cmr, err := c.unpack(p, c.octetAligned)
	if err != nil {
		return nil, err
	}
	// The far end may be a GSM or 3G radio that asks for a lower mode
	// (RFC 4867 §4.3.1). AMR-WB calls stay in the mode of the answer.
	if c.sid != FTSID && c.modes>>cmr&1 != 0 {
		c.mode = int(cmr)
	}
	var out []int16
	for _, f := range frames {
		if f.FT == FTNoData {
			// Nothing transmitted: let the decoder conceal (DTX/comfort noise).
			f = Frame{FT: FTNoData}
		}
		pcm, err := c.fc.DecodeFrame(c.storage(f))
		if err != nil {
			return nil, err
		}
		out = append(out, pcm...)
	}
	return out, nil
}

// Close releases codec state.
func Close(c Codec) {
	if a, ok := c.(*amrCodec); ok {
		a.fc.Close()
	}
}
