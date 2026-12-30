package webui

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// Use the production SQLite driver, observing only statements on the test connection.
const trackGainCountingSQLite = "sqlite-track-gain-count"

var registerTrackGainCountingSQLite sync.Once

type trackGainCountingDriver struct{ driver.Driver }

func (d trackGainCountingDriver) Open(dsn string) (driver.Conn, error) {
	c, err := d.Driver.Open(dsn)
	if err != nil {
		return nil, err
	}
	return &trackGainCountingConn{Conn: c}, nil
}

type trackGainCountingConn struct {
	driver.Conn
	queries []string
}

func (c *trackGainCountingConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	r, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if err != driver.ErrSkip {
		c.queries = append(c.queries, q)
	}
	return r, err
}

func (c *trackGainCountingConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
}

func (c *trackGainCountingConn) CheckNamedValue(v *driver.NamedValue) error {
	if check, ok := c.Conn.(driver.NamedValueChecker); ok {
		return check.CheckNamedValue(v)
	}
	return driver.ErrSkip
}

func (c *trackGainCountingConn) Prepare(q string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), q)
}

func (c *trackGainCountingConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	s, err := c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	return &trackGainCountingStmt{Stmt: s, c: c, q: q}, nil
}

type trackGainCountingStmt struct {
	driver.Stmt
	c *trackGainCountingConn
	q string
}

func (s *trackGainCountingStmt) Query(args []driver.Value) (driver.Rows, error) {
	s.c.queries = append(s.c.queries, s.q)
	return s.Stmt.Query(args)
}

func (s *trackGainCountingStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	s.c.queries = append(s.c.queries, s.q)
	return s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
}

func TestTrackGainResolveSkipsDuplicateTrackQueryForLocalFile(t *testing.T) {
	// sql.Open does not connect; access the real driver's instance for the wrapper.
	base, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	registerTrackGainCountingSQLite.Do(func() {
		sql.Register(trackGainCountingSQLite, trackGainCountingDriver{base.Driver()})
	})
	base.Close()

	for _, tt := range []struct {
		name, source            string
		stream, knownFile, need bool
		trackQueries            int
	}{
		{"local_file_skips_track_query", analyzer.LoudnessOverview, false, true, true, 0},
		{"known_stream_download_still_resolves_loudness", analyzer.LoudnessBS1770, true, true, false, 0},
		{"unknown_stream_download_still_resolves_loudness", analyzer.LoudnessBS1770, true, false, false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newTgFix(t, nil)
			t.Cleanup(f.s.Close)
			lib := filepath.Join(f.vol, "Engine Library", "Database2", "m.db")
			db, err := sql.Open(trackGainCountingSQLite, (&url.URL{Scheme: "file", Path: lib}).String())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			ctx := t.Context()
			if _, err := db.ExecContext(ctx, "ALTER TABLE Track ADD COLUMN uri TEXT"); err != nil {
				t.Fatal(err)
			}
			id, file := int64(1), f.drive
			if tt.stream {
				id = 2
				dl := filepath.Join(f.s.shadow.dataRoot, "downloads", "TIDAL", strings.Repeat("a", 40)+".wav")
				wave, err := os.ReadFile(f.drive)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(dl), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dl, wave, 0o644); err != nil {
					t.Fatal(err)
				}
				fp, err := analyzer.OverviewFileFingerprint(dl)
				if err != nil {
					t.Fatal(err)
				}
				ov := t.TempDir()
				if err := writeStreamOverviewLoudness(ov, fp, analyzer.FileLoudness{LUFS: -14.5, PeakDB: -1}); err != nil {
					t.Fatal(err)
				}
				f.s.streamOvMu.Lock()
				f.s.streamOv = &streamOverviewQueue{dir: ov}
				f.s.streamOvMu.Unlock()
				if _, err := db.ExecContext(ctx, "UPDATE Track SET path=? WHERE id=?", dl, id); err != nil {
					t.Fatal(err)
				}
				file = dl
			}
			if !tt.knownFile {
				file = ""
			}
			got := f.s.trackGainResolve(ctx, db, lib, trackGainKey{tgLibUUID, id}, file)
			if got.loud == nil || got.loud.Source != tt.source || got.need != tt.need || (tt.stream && got.loud.LUFS != -14.5) {
				t.Fatalf("loudness=%+v need=%v; want %q need=%v", got.loud, got.need, tt.source, tt.need)
			}
			conn, err := db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.Raw(func(raw any) error {
				queries := raw.(*trackGainCountingConn).queries
				count := 0
				for _, q := range queries {
					if strings.Contains(q, "FROM Track") {
						count++
					}
				}
				if count != tt.trackQueries {
					t.Errorf("FROM Track queries=%d; want %d (all queries=%q)", count, tt.trackQueries, queries)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
