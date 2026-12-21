//go:build cgo

// Package amrnb links the AMR (narrowband) speech codec of opencore-amr,
// Apache-2.0, and registers it with media. Import it for its side effect:
//
//	import _ "github.com/xarvel/MudiVoLTE/volte/media/amrnb"
//
// It links the distribution's shared runtime (link_shared.go), or with the
// amrwb_static build tag the static archive (link_static.go), as media/amrwb
// does.
package amrnb

/*
void *Encoder_Interface_init(int dtx);
int   Encoder_Interface_Encode(void *state, int mode, const short *speech, unsigned char *out, int force_speech);
void  Encoder_Interface_exit(void *state);
void *Decoder_Interface_init(void);
void  Decoder_Interface_Decode(void *state, const unsigned char *in, short *out, int bfi);
void  Decoder_Interface_exit(void *state);
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"

	"github.com/xarvel/MudiVoLTE/volte/media"
)

func init() { media.NewAMRCoder = New }

// Coder holds one encoder and one decoder state.
type Coder struct {
	mu  sync.Mutex
	enc unsafe.Pointer
	dec unsafe.Pointer
}

// New allocates codec state.
func New() (media.FrameCoder, error) {
	enc, dec := C.Encoder_Interface_init(0), C.Decoder_Interface_init()
	if enc == nil || dec == nil {
		if enc != nil {
			C.Encoder_Interface_exit(enc)
		}
		if dec != nil {
			C.Decoder_Interface_exit(dec)
		}
		return nil, errors.New("AMR codec init failed")
	}
	return &Coder{enc: enc, dec: dec}, nil
}

// EncodeFrame encodes 160 samples (20 ms at 8 kHz) to a storage frame.
func (c *Coder) EncodeFrame(pcm []int16, mode int) ([]byte, error) {
	if len(pcm) != 160 {
		return nil, errors.New("AMR frame is 160 samples")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enc == nil {
		return nil, errors.New("codec closed")
	}
	var out [64]C.uchar
	n := C.Encoder_Interface_Encode(c.enc, C.int(mode), (*C.short)(unsafe.Pointer(&pcm[0])), &out[0], 0)
	if n <= 0 {
		return nil, errors.New("AMR encode failed")
	}
	return C.GoBytes(unsafe.Pointer(&out[0]), n), nil
}

// DecodeFrame decodes one storage frame to 160 samples.
func (c *Coder) DecodeFrame(storage []byte) ([]int16, error) {
	if len(storage) == 0 {
		return nil, errors.New("empty frame")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dec == nil {
		return nil, errors.New("codec closed")
	}
	in := make([]byte, 64) // decoder may read a full frame's worth
	copy(in, storage)
	out := make([]int16, 160)
	C.Decoder_Interface_Decode(c.dec, (*C.uchar)(unsafe.Pointer(&in[0])), (*C.short)(unsafe.Pointer(&out[0])), 0)
	return out, nil
}

// Close frees the codec state.
func (c *Coder) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enc != nil {
		C.Encoder_Interface_exit(c.enc)
		c.enc = nil
	}
	if c.dec != nil {
		C.Decoder_Interface_exit(c.dec)
		c.dec = nil
	}
}
