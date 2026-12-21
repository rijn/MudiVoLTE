//go:build cgo

package amrnb

import (
	"math"
	"testing"

	"github.com/xarvel/MudiVoLTE/volte/media"
)

// goertzel returns the power of freq in pcm.
func goertzel(pcm []int16, rate int, freq float64) float64 {
	k := 2 * math.Cos(2*math.Pi*freq/float64(rate))
	var s1, s2 float64
	for _, x := range pcm {
		s := float64(x) + k*s1 - s2
		s2, s1 = s1, s
	}
	return s1*s1 + s2*s2 - k*s1*s2
}

// A 1 kHz tone survives encode → RFC 4867 packing → decode at every mode the
// live offer allows, in both payload formats.
func TestCodecThroughPayload(t *testing.T) {
	for _, fmtp := range []string{"mode-set=0,2,4,7", "mode-set=7;octet-align=1", "mode-set=0", ""} {
		enc, err := media.NewCodec(media.Params{Name: "AMR", Fmtp: fmtp})
		if err != nil {
			t.Fatal(err)
		}
		dec, _ := media.NewCodec(media.Params{Name: "AMR", Fmtp: fmtp})
		var out []int16
		for f := 0; f < 50; f++ {
			pcm := make([]int16, 160)
			for i := range pcm {
				pcm[i] = int16(6000 * math.Sin(2*math.Pi*1000*float64(f*160+i)/8000))
			}
			payload, err := enc.Encode(pcm)
			if err != nil {
				t.Fatal(err)
			}
			got, err := dec.Decode(payload)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, got...)
		}
		tail := out[len(out)/2:]
		p1k, p3k := goertzel(tail, 8000, 1000), goertzel(tail, 8000, 3000)
		if p1k < 100*p3k {
			t.Errorf("fmtp %q: 1 kHz not dominant (%.3g vs %.3g)", fmtp, p1k, p3k)
		}
		media.Close(enc)
		media.Close(dec)
	}
}

// The far end's codec mode request is followed within the mode-set.
func TestCodecModeRequest(t *testing.T) {
	c, err := media.NewCodec(media.Params{Name: "AMR", Fmtp: "mode-set=0,2,7;octet-align=1"})
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close(c)
	for _, x := range []struct{ cmr, want byte }{{15, 7}, {2, 2}, {5, 2}, {15, 2}, {0, 0}, {7, 7}} {
		if _, err := c.Decode([]byte{x.cmr << 4, 15<<3 | 4}); err != nil {
			t.Fatal(err)
		}
		p, err := c.Encode(make([]int16, 160))
		if err != nil {
			t.Fatal(err)
		}
		if ft := p[1] >> 3 & 15; ft != x.want {
			t.Errorf("request %d: sending mode %d, want %d", x.cmr, ft, x.want)
		}
	}
}
