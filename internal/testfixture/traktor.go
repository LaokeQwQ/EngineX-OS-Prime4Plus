package testfixture

// Synthetic Traktor data for the #505 tests: a TRAKTOR4 frame tree, an ID3v2 tag that carries it
// in a private frame, and a short MPEG-1 Layer III stream with a LAME Info frame. Built from the
// published format descriptions; no real Traktor file is involved.

import (
	"encoding/binary"
	"math"
	"unicode/utf16"
)

// TraktorFrame is one node of the TRAKTOR4 tree: Data for a leaf, Kids otherwise.
type TraktorFrame struct {
	ID   string
	Data []byte
	Kids []TraktorFrame
}

// Bytes encodes the frame. countsChildWord selects the length convention: false, the length is the
// content's size; true, it also counts the 4-byte child-count word.
func (f TraktorFrame) Bytes(countsChildWord bool) []byte {
	content := f.Data
	if len(f.Kids) > 0 {
		content = nil
		for _, k := range f.Kids {
			content = append(content, k.Bytes(countsChildWord)...)
		}
	}
	id := []byte(("    " + f.ID)[len(f.ID):]) // " HDR": the blank in front, as in real files (#505)
	out := []byte{id[3], id[2], id[1], id[0]}
	n := uint32(len(content))
	if countsChildWord {
		n += 4
	}
	out = le.AppendUint32(out, n)
	out = le.AppendUint32(out, uint32(len(f.Kids)))
	return append(out, content...)
}

// TraktorU32, TraktorF32 and TraktorString are leaf values.
func TraktorU32(v uint32) []byte { return le.AppendUint32(nil, v) }
func TraktorF32(v float64) []byte {
	return le.AppendUint32(nil, math.Float32bits(float32(v)))
}
func TraktorString(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := le.AppendUint32(nil, uint32(len(u)))
	for _, c := range u {
		b = le.AppendUint16(b, c)
	}
	return b
}

// TraktorCue is one CUEP entry; HotCue counts from 0, -1 is none.
type TraktorCue struct {
	Name     string
	Type     uint32
	StartMS  float64
	LengthMS float64
	HotCue   int32
}

// TraktorCUEP encodes a CUEP value.
func TraktorCUEP(cues []TraktorCue) []byte {
	b := le.AppendUint32(nil, uint32(len(cues)))
	for i, c := range cues {
		b = le.AppendUint32(b, 1)
		b = append(b, TraktorString(c.Name)...)
		b = le.AppendUint32(b, uint32(i))
		b = le.AppendUint32(b, c.Type)
		b = le.AppendUint64(b, math.Float64bits(c.StartMS))
		b = le.AppendUint64(b, math.Float64bits(c.LengthMS))
		b = le.AppendUint32(b, 0xffffffff) // repeats -1
		b = le.AppendUint32(b, uint32(c.HotCue))
	}
	return b
}

// TraktorSampleCues are the #505 reporter's markers.
var TraktorSampleCues = []TraktorCue{
	{Name: "AutoGrid", Type: 4, StartMS: 36.882, HotCue: 0},
	{Name: "n.n.", Type: 0, StartMS: 30756.881, HotCue: 1},
	{Name: "n.n.", Type: 0, StartMS: 230436.881, HotCue: 7},
}

// TraktorTree builds TRMD with HDR (VRSN 7) and DATA (HBPM, MKEY, TKEY and CUEP).
func TraktorTree(bpm float64, mkey int, cues []TraktorCue) TraktorFrame {
	data := []TraktorFrame{{ID: "HBPM", Data: TraktorF32(bpm)}}
	if mkey >= 0 {
		data = append(data, TraktorFrame{ID: "MKEY", Data: TraktorU32(uint32(mkey))}, TraktorFrame{ID: "TKEY", Data: TraktorString("10m")})
	}
	if cues != nil {
		data = append(data, TraktorFrame{ID: "CUEP", Data: TraktorCUEP(cues)})
	}
	return TraktorFrame{ID: "TRMD", Kids: []TraktorFrame{
		{ID: "HDR", Kids: []TraktorFrame{
			{ID: "VRSN", Data: TraktorU32(7)},
			{ID: "FMOD", Data: []byte{23, 12, 0xe2, 0x07}},
		}},
		{ID: "DATA", Kids: data},
	}}
}

// TraktorSample is the reporter's tag: VRSN 7, HBPM 125.0002670288086, three markers.
func TraktorSample() TraktorFrame {
	return TraktorTree(125.0002670288086, 12, TraktorSampleCues)
}

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

// ID3Frame is a raw ID3v2 frame (id, content).
type ID3Frame struct {
	ID      string
	Content []byte
}

// PrivFrame is a PRIV frame owned by owner.
func PrivFrame(owner string, data []byte) ID3Frame {
	return ID3Frame{ID: "PRIV", Content: append(append([]byte(owner), 0), data...)}
}

// ID3Tag builds an ID3v2.<major> tag (3 or 4) with the frames and some padding.
func ID3Tag(major byte, frames ...ID3Frame) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f.ID...)
		if major == 4 {
			body = append(body, syncsafe(len(f.Content))...)
		} else {
			body = binary.BigEndian.AppendUint32(body, uint32(len(f.Content)))
		}
		body = append(body, 0, 0)
		body = append(body, f.Content...)
	}
	body = append(body, make([]byte, 64)...)
	h := append([]byte("ID3"), major, 0, 0)
	h = append(h, syncsafe(len(body))...)
	return append(h, body...)
}

// MP3Stream44k is a 44.1 kHz, 128 kbps MPEG-1 Layer III stream of frames silent frames led by an
// Info frame with a LAME extension (encoder delay delay), as LAME writes for a CBR file.
func MP3Stream44k(frames, delay int) []byte {
	const size = 417 // 144 * 128000 / 44100, no padding
	b := make([]byte, frames*size)
	for i := 0; i < frames; i++ {
		binary.BigEndian.PutUint32(b[i*size:], 0xfffb9040) // MPEG-1 L3, 128 kbps, 44.1 kHz, joint stereo
	}
	p := 4 + 32
	copy(b[p:], "Info")
	binary.BigEndian.PutUint32(b[p+4:], 1)
	binary.BigEndian.PutUint32(b[p+8:], uint32(frames-1))
	copy(b[p+12:], "LAME3.100")
	v := uint32(delay&0xfff) << 12
	b[p+12+21], b[p+12+22], b[p+12+23] = byte(v>>16), byte(v>>8), byte(v)
	return b
}

// TraktorPayload is the tree as Traktor stores it: with some hundred zero bytes behind it.
func TraktorPayload(tree TraktorFrame, countsChildWord bool) []byte {
	return append(tree.Bytes(countsChildWord), make([]byte, 514)...)
}

// TraktorMP3 is a complete MP3 file: an ID3v2.3 tag with a title and the TRAKTOR4 frame (nil:
// none), then MP3Stream44k.
func TraktorMP3(tree *TraktorFrame, frames, delay int) []byte {
	fs := []ID3Frame{{ID: "TIT2", Content: append([]byte{0}, "Sample"...)}}
	if tree != nil {
		fs = append(fs, PrivFrame("TRAKTOR4", TraktorPayload(*tree, false)))
	}
	return append(ID3Tag(3, fs...), MP3Stream44k(frames, delay)...)
}
