// Mod compatibility is about the vendor Engine binary, not the EngineX bundle
// label (which can even be a provisionally installed OTA candidate).
package mods

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/installer/proto"
)

// CompatibilityError distinguishes a rejected firmware/board declaration or
// host mismatch from archive, path validation and lifecycle errors.
type CompatibilityError struct {
	Reason   string
	canForce bool
}

func (e *CompatibilityError) Error() string { return "mod compatibility: " + e.Reason }

// CompatibilityOptions are exclusively an in-process caller choice. No HTTP
// handler takes these flags from a request or from the archive.
type CompatibilityOptions struct{ ForceCompatibility bool }

// Keep the wire representation to distinguish missing (legacy) from explicit
// null, empty, or mistyped restrictions. Bound all manifest input at its reader.
type compatFields struct {
	MinEngineVersion json.RawMessage `json:"minEngineVersion,omitempty"`
	MaxEngineVersion json.RawMessage `json:"maxEngineVersion,omitempty"`
	SupportedBoards  json.RawMessage `json:"supportedBoards,omitempty"`
}

func (c compatFields) declared() bool {
	return c.MinEngineVersion != nil || c.MaxEngineVersion != nil || c.SupportedBoards != nil
}

type engineVersion [4]uint32

func parseVersion(s string) (engineVersion, int, bool) {
	var v engineVersion
	parts := strings.Split(s, ".")
	if len(parts) < 3 || len(parts) > 4 {
		return v, 0, false
	}
	for i, p := range parts {
		if len(p) == 0 || len(p) > 10 || strings.Trim(p, "0123456789") != "" {
			return v, 0, false
		}
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return v, 0, false
		}
		v[i] = uint32(n)
	}
	return v, len(parts), true
}

type modHost struct{ version, board string }

func (h modHost) identity() string {
	if _, _, ok := parseVersion(h.version); !ok || h.board == "" {
		return ""
	}
	return h.version + ":" + h.board
}

func (c compatFields) check(host func() modHost) *CompatibilityError {
	if !c.declared() {
		return nil
	}
	type bound struct {
		set  bool
		v    engineVersion
		text string
	}
	var lo, hi bound
	for _, field := range []struct {
		name string
		raw  json.RawMessage
		dst  *bound
	}{
		{"minEngineVersion", c.MinEngineVersion, &lo}, {"maxEngineVersion", c.MaxEngineVersion, &hi},
	} {
		if field.raw == nil {
			continue
		}
		var s string
		if json.Unmarshal(field.raw, &s) != nil {
			s = ""
		}
		v, n, ok := parseVersion(s)
		if !ok {
			return &CompatibilityError{Reason: fmt.Sprintf("invalid %s: expected a 3- or 4-part numeric version", field.name)}
		}
		// A three-component upper bound covers all patchlevels of that stock
		// release. Supply four components to express an exact build limit.
		if n == 3 && field.dst == &hi {
			v[3] = ^uint32(0)
		}
		*field.dst = bound{true, v, s}
	}
	if lo.set && hi.set && slices.Compare(lo.v[:], hi.v[:]) > 0 {
		return &CompatibilityError{Reason: "minEngineVersion exceeds maxEngineVersion"}
	}
	var boards []string
	if c.SupportedBoards != nil {
		if json.Unmarshal(c.SupportedBoards, &boards) != nil || len(boards) == 0 || len(boards) > 64 {
			return &CompatibilityError{Reason: "supportedBoards must be a non-empty list of board IDs (at most 64)"}
		}
		for i, s := range boards {
			b, ok := proto.LookupBoard(s)
			if !ok || !strings.EqualFold(b.Code, s) {
				return &CompatibilityError{Reason: fmt.Sprintf("invalid supportedBoards ID %q", s)}
			}
			boards[i] = b.Code
		}
	}
	// Validate the manifest independently of this deck.
	if host == nil {
		return nil
	}
	h := host()
	v, _, known := parseVersion(h.version)
	if (lo.set || hi.set) && !known {
		return &CompatibilityError{Reason: "cannot identify stock Engine version"}
	}
	if len(boards) > 0 && h.board == "" {
		return &CompatibilityError{Reason: "cannot identify deck board"}
	}
	if lo.set && slices.Compare(v[:], lo.v[:]) < 0 || hi.set && slices.Compare(v[:], hi.v[:]) > 0 {
		return &CompatibilityError{Reason: fmt.Sprintf("stock Engine %s outside declared bounds (min %q, max %q)", h.version, lo.text, hi.text), canForce: h.identity() != ""}
	}
	if len(boards) > 0 && !slices.Contains(boards, h.board) {
		return &CompatibilityError{Reason: fmt.Sprintf("board %s not in supportedBoards %v", h.board, boards), canForce: h.identity() != ""}
	}
	return nil
}

func deckBoard(dt []byte) string {
	var code string
	for _, token := range strings.Split(string(dt), "\x00") {
		s, ok := strings.CutPrefix(strings.ToLower(token), "inmusic,")
		if !ok {
			continue
		}
		b, ok := proto.LookupBoard(s)
		if !ok || s != b.Code {
			continue
		}
		if code != "" && code != b.Code {
			return ""
		}
		code = b.Code
	}
	return code
}

// The six exact IDs are attested in the UI hook, boot report and baseupgrade
// tables. Unknown images are not inferred from /etc/version, os-release or a
// mutable /data version marker.
var stockEngineBuilds = map[string]string{
	"be537e908121e76164ddbbf9730d472ba0b8f9d4": "5.3.0",
	"b946c3b8d99d32998c8197d5dc905a6bddaa5d2f": "5.3.0",
	"040335918db1144f0c3452d6f23088d3c3a94613": "5.3.0",
	"cc223c8741b465a49a983619bae9fab0bc132958": "5.4.0",
	"1e672e735deaef5f96f66a89bd0c22fc7942f47a": "5.4.0",
	"aa7f6cc4b06396d69a498e5e0228649ad58f9729": "5.4.0",
}

func stockNoteVersion(buf []byte, order binary.ByteOrder) string {
	for len(buf) >= 12 {
		n, s, t := uint64(order.Uint32(buf)), uint64(order.Uint32(buf[4:])), order.Uint32(buf[8:])
		buf = buf[12:]
		ns, ss := (n+3)&^uint64(3), (s+3)&^uint64(3)
		if ns+ss > uint64(len(buf)) {
			break
		}
		if n == 4 && s == 20 && t == 3 && bytes.Equal(buf[:4], []byte("GNU\x00")) {
			return stockEngineBuilds[hex.EncodeToString(buf[ns:ns+s])]
		}
		buf = buf[ns+ss:]
	}
	return ""
}

func detectModHost() modHost {
	var h modHost
	if dt, err := os.ReadFile("/sys/firmware/devicetree/base/compatible"); err == nil {
		h.board = deckBoard(dt)
	}
	if f, err := elf.Open("/usr/Engine/Engine"); err == nil {
		defer f.Close()
		for _, p := range f.Progs {
			if p.Type != elf.PT_NOTE || p.Filesz > 4096 {
				continue
			}
			if b, err := io.ReadAll(io.LimitReader(p.Open(), 4097)); err == nil && len(b) <= 4096 {
				if v := stockNoteVersion(b, f.ByteOrder); v != "" {
					h.version = v
					break
				}
			}
		}
	}
	return h
}
