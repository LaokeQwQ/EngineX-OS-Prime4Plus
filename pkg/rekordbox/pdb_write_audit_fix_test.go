package rekordbox

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

func TestRewritePDBMetadataSharedStringOffsetAndPageIntegrity(t *testing.T) {
	// Build a minimal valid PDB where:
	// - Table 0 (Tracks) has a real header page (flag 0x64) and a data page
	//   whose Track row shares one empty-string offset across slots 15 and 16
	//   (like real Rekordbox deduplicated empty strings) AND sits as the sole
	//   (last) row on the page with trailing free-space padding.
	// - Table directory carries a stale pre-compaction empty_candidate index.
	const pageSize = 4096
	raw := make([]byte, pageSize*3)
	binary.LittleEndian.PutUint32(raw[4:], pageSize)
	binary.LittleEndian.PutUint32(raw[8:], 1)  // 1 table (Tracks)
	binary.LittleEndian.PutUint32(raw[12:], 3) // next unused page
	binary.LittleEndian.PutUint32(raw[20:], 1)
	// Table 0 entry: type=0, stale empty_candidate=99, first=1, last=2.
	binary.LittleEndian.PutUint32(raw[28:], 0)
	binary.LittleEndian.PutUint32(raw[32:], 99)
	binary.LittleEndian.PutUint32(raw[36:], 1)
	binary.LittleEndian.PutUint32(raw[40:], 2)

	// Page 1: header page with flag 0x64 and next=2.
	p1 := raw[pageSize : 2*pageSize]
	binary.LittleEndian.PutUint32(p1[4:], 1)
	binary.LittleEndian.PutUint32(p1[8:], 0)
	binary.LittleEndian.PutUint32(p1[12:], 2)
	p1[27] = 0x64

	// Page 2: data page with 1 track row where slots 0..16,18,19 all share one
	// empty string at offset 136, plus distinct title (17) and path (20), plus
	// intentionally dirty high byte p2[26]=0x7f to ensure serialize clears it.
	p2 := raw[2*pageSize : 3*pageSize]
	binary.LittleEndian.PutUint32(p2[4:], 2)
	binary.LittleEndian.PutUint32(p2[8:], 0)
	p2[24] = 1
	p2[26] = 0x7f
	p2[27] = 0x24

	row := make([]byte, 136)
	binary.LittleEndian.PutUint32(row[8:], 44100)
	binary.LittleEndian.PutUint32(row[72:], 7) // trackID = 7
	emptyOff := uint16(len(row))
	row = append(row, EncodeDeviceSQLString("")...)
	titleOff := uint16(len(row))
	row = append(row, EncodeDeviceSQLString("Original Title")...)
	pathOff := uint16(len(row))
	row = append(row, EncodeDeviceSQLString("/Contents/Track7.mp3")...)
	for i := 0; i < 21; i++ {
		off := emptyOff
		switch i {
		case 17:
			off = titleOff
		case 20:
			off = pathOff
		}
		binary.LittleEndian.PutUint16(row[94+2*i:], off)
	}
	copy(p2[40:], row)
	// Row index for 1 live row at heap offset 0.
	binary.LittleEndian.PutUint16(p2[pageSize-6:], 0)
	binary.LittleEndian.PutUint16(p2[pageSize-4:], 1)
	binary.LittleEndian.PutUint16(p2[30:], uint16(len(row)))

	updated, err := RewritePDBMetadata(raw, map[uint32]Metadata{
		7: {
			Genre:   "Techno",
			Label:   "EngineX",
			Comment: "Peak Hour",
		},
	})
	if err != nil {
		t.Fatalf("RewritePDBMetadata: %v", err)
	}

	tmp := filepath.Join(t.TempDir(), "export.pdb")
	if err := os.WriteFile(tmp, updated, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckPDBExtent(tmp); err != nil {
		t.Fatalf("CheckPDBExtent failed on rewritten PDB: %v", err)
	}

	lib, err := ParsePDB(bytes.NewReader(updated), int64(len(updated)))
	if err != nil {
		t.Fatalf("ParsePDB: %v", err)
	}
	if len(lib.Tracks) != 1 {
		t.Fatalf("tracks = %d, want 1", len(lib.Tracks))
	}
	tr := lib.Tracks[0]
	if tr.Comment != "Peak Hour" || tr.Genre != "Techno" || tr.Label != "EngineX" || tr.Title != "Original Title" || tr.Path != "/Contents/Track7.mp3" {
		t.Fatalf("unexpected track metadata: %+v", tr)
	}

	// Verify table 0 header page kept 0x40 flag (0x64) and valid empty_candidate,
	// and slot 15 (which shared emptyOff with comment slot 16) is STILL empty.
	nt := int(binary.LittleEndian.Uint32(updated[8:]))
	for ti := 0; ti < nt; ti++ {
		off := 28 + ti*16
		typ := binary.LittleEndian.Uint32(updated[off:])
		emptyCand := binary.LittleEndian.Uint32(updated[off+4:])
		first := binary.LittleEndian.Uint32(updated[off+8:])
		if emptyCand != 0 && emptyCand != uint32(len(updated)/pageSize) {
			t.Fatalf("table %d empty_candidate = %d, want 0 or %d", typ, emptyCand, len(updated)/pageSize)
		}
		hp := updated[int(first)*pageSize : int(first+1)*pageSize]
		if hp[27]&0x40 == 0 {
			t.Fatalf("table %d header page %d lost 0x40 header flag: got %#x", typ, first, hp[27])
		}
		if typ == 0 {
			dpNo := binary.LittleEndian.Uint32(hp[12:])
			dp := updated[int(dpNo)*pageSize : int(dpNo+1)*pageSize]
			if dp[26] != 0 {
				t.Fatalf("track data page leaked stale byte 26: %#x", dp[26])
			}
			rows, err := pdbPageRows(dp, pageSize, int(binary.LittleEndian.Uint32(dp[24:])&0x1fff))
			if err != nil || len(rows) != 1 {
				t.Fatalf("pdbPageRows: len=%d err=%v", len(rows), err)
			}
			slot15Off := int(binary.LittleEndian.Uint16(rows[0][94+2*15:]))
			slot16Off := int(binary.LittleEndian.Uint16(rows[0][94+2*16:]))
			if slot15Off == slot16Off {
				t.Fatalf("slot 15 and slot 16 still alias offset %d", slot15Off)
			}
			s15, err := readDeviceSQLString(rows[0], slot15Off)
			if err != nil || s15 != "" {
				t.Fatalf("shared sibling slot 15 was clobbered: %q (err=%v)", s15, err)
			}
			s16, err := readDeviceSQLString(rows[0], slot16Off)
			if err != nil || s16 != "Peak Hour" {
				t.Fatalf("comment slot 16 = %q (err=%v), want Peak Hour", s16, err)
			}
		}
	}
}

func TestRewritePDBMetadataMultiPageCleanCopyAnd4ByteAlignment(t *testing.T) {
	// Start from testfixture.PDB() (4 tracks on one page) and expand comments so
	// rows spill across multiple data pages. Every data page must have clean
	// bitmasks, valid free_size/used_size, and 4-byte-aligned row offsets.
	raw := testfixture.PDB()
	updated, err := RewritePDBMetadata(raw, map[uint32]Metadata{
		1: {Genre: "House", Label: "L1", Comment: strings.Repeat("A", 1400)},
		2: {Genre: "Techno", Label: "L2", Comment: strings.Repeat("B", 1400)},
		3: {Genre: "Trance", Label: "L3", Comment: strings.Repeat("C", 1400)},
		4: {Genre: "DnB", Label: "L4", Comment: strings.Repeat("D", 1400)},
	})
	if err != nil {
		t.Fatalf("RewritePDBMetadata: %v", err)
	}
	origLib, err := ParsePDB(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("ParsePDB(orig): %v", err)
	}
	lib, err := ParsePDB(bytes.NewReader(updated), int64(len(updated)))
	if err != nil {
		t.Fatalf("ParsePDB: %v", err)
	}
	if len(lib.Tracks) != len(origLib.Tracks) {
		t.Fatalf("tracks = %d, want %d", len(lib.Tracks), len(origLib.Tracks))
	}

	ps := int(binary.LittleEndian.Uint32(updated[4:]))
	nt := int(binary.LittleEndian.Uint32(updated[8:]))
	for ti := 0; ti < nt; ti++ {
		off := 28 + ti*16
		first := binary.LittleEndian.Uint32(updated[off+8:])
		last := binary.LittleEndian.Uint32(updated[off+12:])
		for pageNo := first; pageNo != 0; {
			p := updated[int(pageNo)*ps : int(pageNo+1)*ps]
			if p[27]&0x40 == 0 {
				count := int(binary.LittleEndian.Uint32(p[24:]) & 0x1fff)
				if p[26] != 0 {
					t.Fatalf("page %d byte 26 = %#x, want 0", pageNo, p[26])
				}
				indexBytes := (count / 16) * 36
				if rem := count % 16; rem != 0 {
					indexBytes += 4 + 2*rem
				}
				freeSize := int(binary.LittleEndian.Uint16(p[28:]))
				usedSize := int(binary.LittleEndian.Uint16(p[30:]))
				if 40+usedSize+freeSize+indexBytes != ps {
					t.Fatalf("page %d size accounting mismatch: 40+%d+%d+%d != %d", pageNo, usedSize, freeSize, indexBytes, ps)
				}
				for i := 0; i < count; i++ {
					base := ps - (i/16)*36
					rowRel := int(binary.LittleEndian.Uint16(p[base-6-2*(i%16):]))
					if rowRel%4 != 0 {
						t.Fatalf("page %d row %d heap offset %d is not 4-byte aligned", pageNo, i, rowRel)
					}
				}
			}
			if pageNo == last {
				break
			}
			pageNo = binary.LittleEndian.Uint32(p[12:])
		}
	}
}
