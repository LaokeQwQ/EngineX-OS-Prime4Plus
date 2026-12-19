package history

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

type Format string

const (
	JSONL Format = "jsonl"
	TXT   Format = "txt"
	CSV   Format = "csv"
	M3U8  Format = "m3u8"
	CUE   Format = "cue"
)

// Recording describes a real continuous WAV mix; pass it for CUE only. Never
// invent an audio filename or positions from the remote source's track offset.
type Recording struct {
	File  string
	Start time.Time
}

func plain(s string) string {
	s = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return ' '
		}
		return c
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
func csvText(s string) string {
	s = plain(s)
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}

// Export writes nothing until the complete output has been validated. For M3U8
// a track without a known local media name becomes a single comment (not a
// dangling EXTINF, a guessed file, or a fetchable URL). JSONL/CSV/TXT include
// all tracks. CUE uses the actual recording start and rejects ambiguous indexes.
func (s *Store) Export(w io.Writer, session string, format Format, recording *Recording) error {
	rows, err := s.Snapshot(session)
	if err != nil {
		return err
	}
	return exportRows(w, rows, format, recording)
}

// ExportAll writes the bounded retained history across all store sessions.
func (s *Store) ExportAll(w io.Writer, format Format, recording *Recording) error {
	rows, err := s.SnapshotAll()
	if err != nil {
		return err
	}
	return exportRows(w, rows, format, recording)
}

// ExportPlays writes a caller-provided bounded play snapshot.
func ExportPlays(w io.Writer, rows []Play, format Format, recording *Recording) error {
	return exportRows(w, rows, format, recording)
}

func exportRows(w io.Writer, rows []Play, format Format, recording *Recording) error {
	var b bytes.Buffer
	var err error
	switch format {
	case JSONL:
		enc := json.NewEncoder(&b)
		for _, p := range rows {
			if err := enc.Encode(p); err != nil {
				return err
			}
		}
	case TXT, CSV, M3U8:
		cw := csv.NewWriter(&b)
		if format == CSV {
			if err := cw.Write([]string{"started_utc", "deck", "artist", "title"}); err != nil {
				return err
			}
		}
		if format == M3U8 {
			b.WriteString("#EXTM3U\n")
		}
		for _, p := range rows {
			at := time.UnixMilli(p.StartedMS).UTC().Format(time.RFC3339Nano)
			a, t := plain(p.Artist), plain(p.Title)
			switch format {
			case TXT:
				fmt.Fprintf(&b, "%s | deck %d | %s - %s\n", at, p.Deck, a, t)
			case CSV:
				if err := cw.Write([]string{at, fmt.Sprint(p.Deck), csvText(p.Artist), csvText(p.Title)}); err != nil {
					return err
				}
			case M3U8:
				if p.Media == "" {
					fmt.Fprintf(&b, "# No local media: %s - %s\n", a, t)
				} else {
					fmt.Fprintf(&b, "#EXTINF:-1,%s - %s\n%s\n", a, t, p.Media)
				}
			}
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return err
		}
	case CUE:
		if recording == nil || !validMedia(recording.File) || !strings.EqualFold(filepath.Ext(recording.File), ".wav") || recording.Start.IsZero() || !validMS(recording.Start.UnixMilli()) || len(rows) > 99 {
			return errors.New("CUE requires a real WAV mix, start time, and at most 99 plays")
		}
		fmt.Fprintf(&b, "FILE %q WAVE\n", recording.File)
		last := int64(-1)
		for i, p := range rows {
			ms := p.StartedMS - recording.Start.UnixMilli()
			if ms < 0 || ms >= 100*60*1000 {
				return errors.New("CUE play outside two-digit minute range")
			}
			frame := ms * 75 / 1000
			if frame <= last {
				return errors.New("CUE entries have indistinguishable start frames")
			}
			last = frame
			scrub := func(s string) string { return strings.NewReplacer("\"", "'", "\\", "/").Replace(plain(s)) }
			fmt.Fprintf(&b, "  TRACK %02d AUDIO\n    TITLE \"%s\"\n    PERFORMER \"%s\"\n    INDEX 01 %02d:%02d:%02d\n", i+1, scrub(p.Title), scrub(p.Artist), frame/4500, (frame/75)%60, frame%75)
		}
	default:
		return errors.New("unsupported history export format")
	}
	_, err = b.WriteTo(w)
	return err
}
