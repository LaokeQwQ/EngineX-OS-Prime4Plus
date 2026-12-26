package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image/png"
)

const (
	maxPNGBytes     = 4 * 1024 * 1024
	minPNGBytes     = 45 // 8-byte signature + 25-byte IHDR + 12-byte IEND
	maxPNGDimension = 4096
)

var pngSignature = [8]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

// validatePNG strictly validates a PNG file in O(1) extra RAM: size bounds,
// 8-byte signature, per-chunk CRC32 integrity, IHDR first, at least one
// non-empty IDAT chunk before IEND, IEND last with no trailing bytes, and
// decoded dimensions within 1..4096.
func validatePNG(data []byte) error {
	if len(data) < minPNGBytes {
		return errors.New("PNG data is too small")
	}
	if len(data) > maxPNGBytes {
		return errors.New("PNG data exceeds 4 MiB limit")
	}
	if !bytes.Equal(data[:8], pngSignature[:]) {
		return errors.New("invalid PNG signature")
	}

	pos := 8
	chunkIdx := 0
	sawIEND := false
	seenIDAT := false

	for pos < len(data) {
		if len(data)-pos < 12 {
			return errors.New("truncated PNG chunk header")
		}
		chunkLen := binary.BigEndian.Uint32(data[pos : pos+4])
		if chunkLen > 0x7fffffff {
			return errors.New("PNG chunk length exceeds specification maximum")
		}
		if uint64(chunkLen) > uint64(len(data)-pos-12) {
			return errors.New("truncated PNG chunk payload")
		}
		chunkType := data[pos+4 : pos+8]
		for _, b := range chunkType {
			if !((b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')) {
				return errors.New("invalid PNG chunk type")
			}
		}
		endPayload := pos + 8 + int(chunkLen)
		wantCRC := binary.BigEndian.Uint32(data[endPayload : endPayload+4])
		gotCRC := crc32.ChecksumIEEE(data[pos+4 : endPayload])
		if gotCRC != wantCRC {
			return fmt.Errorf("PNG chunk %q CRC mismatch", string(chunkType))
		}

		if chunkIdx == 0 {
			if string(chunkType) != "IHDR" || chunkLen != 13 {
				return errors.New("first PNG chunk must be 13-byte IHDR")
			}
		}
		if string(chunkType) == "IDAT" && chunkLen > 0 {
			seenIDAT = true
		}

		pos = endPayload + 4
		chunkIdx++

		if string(chunkType) == "IEND" {
			if chunkLen != 0 {
				return errors.New("IEND chunk must have zero length")
			}
			if pos != len(data) {
				return errors.New("trailing bytes after PNG IEND chunk")
			}
			sawIEND = true
			break
		}
	}

	if !sawIEND {
		return errors.New("missing PNG IEND chunk")
	}
	if !seenIDAT {
		return errors.New("missing PNG IDAT chunk")
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("invalid PNG header: %w", err)
	}
	if cfg.Width < 1 || cfg.Width > maxPNGDimension || cfg.Height < 1 || cfg.Height > maxPNGDimension {
		return fmt.Errorf("PNG dimensions %dx%d out of range (1..%d)", cfg.Width, cfg.Height, maxPNGDimension)
	}
	return nil
}
