package reflector

// Serialization in the Async::Msg format used by SvxLink:
//   - integers are big-endian
//   - std::string:     uint16 length + bytes
//   - std::vector<T>:  uint16 count + elements
// TCP frame: uint32 length (big-endian) + payload.
// The payload starts with a uint16 message type.

import (
	"encoding/binary"
	"errors"
)

// TCP message types (see ReflectorMsg.h)
const (
	msgHeartbeat         = 1
	msgProtoVer          = 5
	msgProtoVerDowngrade = 6
	msgAuthChallenge     = 10
	msgAuthResponse      = 11
	msgAuthOk            = 12
	msgError             = 13
	msgServerInfo        = 100
	msgNodeList          = 101
	msgNodeJoined        = 102
	msgNodeLeft          = 103
	msgTalkerStart       = 104
	msgTalkerStop        = 105
	msgSelectTG          = 106
	msgTgMonitor         = 107
	msgRequestQsy        = 109
	msgNodeInfo          = 111
)

// UDP message types
const (
	udpHeartbeat         = 1
	udpAudio             = 101
	udpFlushSamples      = 102
	udpAllSamplesFlushed = 103
)

// Protocol V2: password authentication, unencrypted UDP.
// Still supported by GeuReflector/SvxReflector
// (MIN_MAJOR_VER = 0, MIN_MINOR_VER = 6), so no certificates are needed.
const (
	protoMajor = 2
	protoMinor = 0
)

const maxFrameSize = 4 * 1024 * 1024

var errShort = errors.New("message too short")

type writer struct{ b []byte }

func newMsg(typ uint16) *writer {
	w := &writer{}
	w.u16(typ)
	return w
}

func (w *writer) u16(v uint16) { w.b = binary.BigEndian.AppendUint16(w.b, v) }
func (w *writer) u32(v uint32) { w.b = binary.BigEndian.AppendUint32(w.b, v) }

func (w *writer) str(s string) {
	w.u16(uint16(len(s)))
	w.b = append(w.b, s...)
}

func (w *writer) bytes(p []byte) {
	w.u16(uint16(len(p)))
	w.b = append(w.b, p...)
}

type reader struct {
	b   []byte
	err error
}

func (r *reader) u16() uint16 {
	if r.err != nil || len(r.b) < 2 {
		r.err = errShort
		return 0
	}
	v := binary.BigEndian.Uint16(r.b)
	r.b = r.b[2:]
	return v
}

func (r *reader) u32() uint32 {
	if r.err != nil || len(r.b) < 4 {
		r.err = errShort
		return 0
	}
	v := binary.BigEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *reader) raw(n int) []byte {
	if r.err != nil || len(r.b) < n {
		r.err = errShort
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) str() string { return string(r.raw(int(r.u16()))) }

func (r *reader) bytes() []byte {
	p := r.raw(int(r.u16()))
	out := make([]byte, len(p))
	copy(out, p)
	return out
}

func (r *reader) strs() []string {
	n := int(r.u16())
	out := make([]string, 0, n)
	for i := 0; i < n && r.err == nil; i++ {
		out = append(out, r.str())
	}
	return out
}
