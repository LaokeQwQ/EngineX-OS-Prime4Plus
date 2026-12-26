// Package lighting provides a bounded OSC 1.0 encoder for optional helper-side
// lighting control. Nothing in this package starts a clock or enables an output.
package lighting

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
)

// Limit datagrams to an unfragmented size on ordinary Ethernet.
const MaxOSCPacket = 1200

var ErrOSCPacket = errors.New("invalid or oversized OSC packet")

// OSCPacket is immutable to callers. The zero value is not a packet.
type OSCPacket struct {
	wire   []byte
	bundle bool
	tag    uint64
}

func (p OSCPacket) Bytes() []byte { return append([]byte(nil), p.wire...) }

func ascii(s string) bool {
	if len(s) >= MaxOSCPacket {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] == 0 || s[i] > 127 {
			return false
		}
	}
	return true
}
func addrOK(s string) bool {
	if len(s) < 2 || s[0] != '/' || s[len(s)-1] == '/' || !ascii(s) || strings.Contains(s, "//") {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < 33 || s[i] > 126 || strings.IndexByte("#*,?[]{}", s[i]) >= 0 {
			return false
		}
	}
	return true
}
func strSize(s string) int { return (len(s) + 4) &^ 3 }
func addString(b []byte, s string) []byte {
	n := len(b)
	b = b[:n+strSize(s)]
	copy(b[n:], s)
	return b
}

// OSCMessage accepts a literal method path (no wildcards) and zero or more
// int32, finite float32, or ASCII string values. Other Go types are errors,
// including int/float64, so a control never silently changes its wire type.
func OSCMessage(address string, args ...any) (OSCPacket, error) {
	if !addrOK(address) || len(args) > MaxOSCPacket/4 {
		return OSCPacket{}, ErrOSCPacket
	}
	n := strSize(address) + ((len(args) + 5) &^ 3) // address and padded comma/types
	for _, arg := range args {
		switch v := arg.(type) {
		case int32:
			n += 4
		case float32:
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return OSCPacket{}, ErrOSCPacket
			}
			n += 4
		case string:
			if !ascii(v) {
				return OSCPacket{}, ErrOSCPacket
			}
			n += strSize(v)
		default:
			return OSCPacket{}, ErrOSCPacket
		}
		if n > MaxOSCPacket {
			return OSCPacket{}, ErrOSCPacket
		}
	}
	if n > MaxOSCPacket {
		return OSCPacket{}, ErrOSCPacket
	}
	wire := make([]byte, 0, n)
	wire = addString(wire, address)
	t := len(wire)
	wire = wire[:t+((len(args)+5)&^3)]
	wire[t] = ','
	for i, arg := range args {
		switch v := arg.(type) {
		case int32:
			wire[t+1+i] = 'i'
			wire = binary.BigEndian.AppendUint32(wire, uint32(v))
		case float32:
			wire[t+1+i] = 'f'
			wire = binary.BigEndian.AppendUint32(wire, math.Float32bits(v))
		case string:
			wire[t+1+i] = 's'
			wire = addString(wire, v)
		}
	}
	return OSCPacket{wire: wire}, nil
}

// OSCBundle takes an OSC/NTP timetag (1 means immediately). Its elements are
// already typed/validated packets. Reject a timed child earlier than its parent.
func OSCBundle(timetag uint64, elements ...OSCPacket) (OSCPacket, error) {
	n := 16
	for _, p := range elements {
		if len(p.wire) == 0 || n+4+len(p.wire) > MaxOSCPacket || p.bundle && timetag != 1 && (p.tag == 1 || p.tag < timetag) {
			return OSCPacket{}, ErrOSCPacket
		}
		n += 4 + len(p.wire)
	}
	b := make([]byte, 8, n)
	copy(b, "#bundle")
	b = binary.BigEndian.AppendUint64(b, timetag)
	for _, p := range elements {
		b = binary.BigEndian.AppendUint32(b, uint32(len(p.wire)))
		b = append(b, p.wire...)
	}
	return OSCPacket{wire: b, bundle: true, tag: timetag}, nil
}
