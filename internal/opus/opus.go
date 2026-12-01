// Package opus is a minimal cgo binding to libopus.
// Requires: libopus-dev (Debian/Raspberry Pi OS: apt install libopus-dev)
package opus

/*
#cgo pkg-config: opus
#include <opus.h>
#include <stdlib.h>

static int enc_setup(OpusEncoder *enc)
{
  int rc;
  rc = opus_encoder_ctl(enc, OPUS_SET_BITRATE(20000));
  if (rc != OPUS_OK) return rc;
  rc = opus_encoder_ctl(enc, OPUS_SET_VBR(1));
  if (rc != OPUS_OK) return rc;
  rc = opus_encoder_ctl(enc, OPUS_SET_SIGNAL(OPUS_SIGNAL_VOICE));
  if (rc != OPUS_OK) return rc;
  return opus_encoder_ctl(enc, OPUS_SET_DTX(0));
}

static int dec_reset(OpusDecoder *dec)
{
  return opus_decoder_ctl(dec, OPUS_RESET_STATE);
}

static int enc_reset(OpusEncoder *enc)
{
  return opus_encoder_ctl(enc, OPUS_RESET_STATE);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// SampleRate is the sample rate SvxLink uses for reflector audio.
const SampleRate = 16000

// MaxPacketSamples is the longest allowed OPUS packet (120 ms).
const MaxPacketSamples = SampleRate * 120 / 1000

func opusErr(code C.int) error {
	return fmt.Errorf("opus: %s", C.GoString(C.opus_strerror(code)))
}

// Decoder decodes OPUS to float PCM (mono).
type Decoder struct {
	dec *C.OpusDecoder
}

func NewDecoder() (*Decoder, error) {
	var rc C.int
	d := C.opus_decoder_create(C.opus_int32(SampleRate), 1, &rc)
	if rc != C.OPUS_OK || d == nil {
		return nil, opusErr(rc)
	}
	return &Decoder{dec: d}, nil
}

func (d *Decoder) Close() {
	if d.dec != nil {
		C.opus_decoder_destroy(d.dec)
		d.dec = nil
	}
}

func (d *Decoder) Reset() {
	if d.dec != nil {
		C.dec_reset(d.dec)
	}
}

// Decode writes the samples to pcm and returns the sample count.
func (d *Decoder) Decode(packet []byte, pcm []float32) (int, error) {
	if len(packet) == 0 || len(pcm) == 0 {
		return 0, errors.New("opus: empty packet or buffer")
	}
	n := C.opus_decode_float(
		d.dec,
		(*C.uchar)(unsafe.Pointer(&packet[0])),
		C.opus_int32(len(packet)),
		(*C.float)(unsafe.Pointer(&pcm[0])),
		C.int(len(pcm)),
		0)
	if n < 0 {
		return 0, opusErr(n)
	}
	return int(n), nil
}

// Encoder encodes float PCM (mono) to OPUS.
type Encoder struct {
	enc *C.OpusEncoder
}

func NewEncoder() (*Encoder, error) {
	var rc C.int
	e := C.opus_encoder_create(C.opus_int32(SampleRate), 1,
		C.OPUS_APPLICATION_AUDIO, &rc)
	if rc != C.OPUS_OK || e == nil {
		return nil, opusErr(rc)
	}
	if rc = C.enc_setup(e); rc != C.OPUS_OK {
		C.opus_encoder_destroy(e)
		return nil, opusErr(rc)
	}
	return &Encoder{enc: e}, nil
}

func (e *Encoder) Close() {
	if e.enc != nil {
		C.opus_encoder_destroy(e.enc)
		e.enc = nil
	}
}

func (e *Encoder) Reset() {
	if e.enc != nil {
		C.enc_reset(e.enc)
	}
}

// Encode encodes exactly one frame (2.5/5/10/20/40/60 ms).
func (e *Encoder) Encode(pcm []float32) ([]byte, error) {
	if len(pcm) == 0 {
		return nil, errors.New("opus: empty frame")
	}
	var buf [1275]byte
	n := C.opus_encode_float(
		e.enc,
		(*C.float)(unsafe.Pointer(&pcm[0])),
		C.int(len(pcm)),
		(*C.uchar)(unsafe.Pointer(&buf[0])),
		C.opus_int32(len(buf)))
	if n < 0 {
		return nil, opusErr(n)
	}
	out := make([]byte, int(n))
	copy(out, buf[:n])
	return out, nil
}

// PacketSamples returns the number of samples in a packet at 16 kHz.
func PacketSamples(packet []byte) int {
	if len(packet) == 0 {
		return 0
	}
	n := C.opus_packet_get_nb_samples(
		(*C.uchar)(unsafe.Pointer(&packet[0])),
		C.opus_int32(len(packet)),
		C.opus_int32(SampleRate))
	if n < 0 {
		return 0
	}
	return int(n)
}
