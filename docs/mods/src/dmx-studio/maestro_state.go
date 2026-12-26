//go:build !officialhelper

package dmxstudio

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

const maestroStateLimit = 96 << 10

type maestroStateJob struct {
	name  string
	value any
	apply func(error)
	done  chan error
}

type maestroStorage struct {
	jobs      chan maestroStateJob
	done      chan struct{}
	lastError string
	pending   string // protected by maestro.mu; at most one submitted job
	closed    bool
	write     func(string, any) error // optional test worker implementation
}

func loadMaestroState(path string, value any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maestroStateLimit+1))
	if err != nil {
		return err
	}
	if len(data) > maestroStateLimit {
		return fmt.Errorf("Maestro state exceeds %d bytes", maestroStateLimit)
	}
	return json.Unmarshal(data, value)
}

var controllerKeyPattern = regexp.MustCompile(`^[0-9.]{0,15}:[0-9]{1,5}/[0-9]{1,5}$`)

func validFavorites(favorites map[string][]string) bool {
	if len(favorites) > 12 {
		return false
	}
	for key, ids := range favorites {
		if !controllerKeyPattern.MatchString(key) || len(ids) == 0 || len(ids) > 128 {
			return false
		}
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			if !planUUID.MatchString(id) || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	return true
}

// queueState is called with maestro.mu held. Snapshots belong to the job until
// it has completed; configuration and favorites are replaced rather than mutated.
func (m *maestro) queueState(name string, value any, apply func(error)) (<-chan error, error) {
	s := &m.storage
	if s.closed || s.pending != "" {
		return nil, modkit.Bad("Wait for Maestro state to save")
	}
	if s.jobs == nil {
		s.jobs, s.done = make(chan maestroStateJob, 1), make(chan struct{})
		go m.saveState(s.jobs, s.done, s.write)
	}
	job := maestroStateJob{name, value, apply, make(chan error, 1)}
	s.pending = name
	s.jobs <- job
	return job.done, nil
}

func (m *maestro) saveState(jobs <-chan maestroStateJob, done chan<- struct{}, write func(string, any) error) {
	defer close(done)
	if write == nil {
		write = modkit.SaveJSON
	}
	for job := range jobs {
		err := write(filepath.Join(m.state, job.name), job.value)
		if err != nil {
			err = fmt.Errorf("save Maestro state: %w", err)
		}
		m.sendMu.Lock()
		m.mu.Lock()
		m.storage.pending = ""
		m.storage.lastError = ""
		if err != nil {
			m.storage.lastError = err.Error()
		}
		job.apply(err)
		m.mu.Unlock()
		m.sendMu.Unlock()
		job.done <- err
	}
}

func (m *maestro) close() {
	m.mu.Lock()
	s := &m.storage
	if !s.closed {
		s.closed = true
		if s.jobs != nil {
			close(s.jobs)
		}
	}
	done := s.done
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (m *maestro) persistAction(action, control string, req map[string]any) error {
	m.sendMu.Lock()
	m.mu.Lock()
	var done <-chan error
	var err error
	switch {
	case action == "maestroConfigure":
		done, err = m.configure(req)
	case control == "favorite":
		done, err = m.editFavorite(req)
	default:
		done, err = m.persistFollow()
	}
	m.mu.Unlock()
	m.sendMu.Unlock()
	if err != nil || done == nil {
		return err
	}
	return <-done
}

func (m *maestro) configure(req map[string]any) (<-chan error, error) {
	if m.socket != nil {
		return nil, modkit.Bad("Stop OSC to change settings")
	}
	b, err := json.Marshal(req["config"])
	if err != nil {
		return nil, err
	}
	c := maestroSettings{AutoStart: m.cfg.AutoStart, FallbackShow: m.cfg.FallbackShow}
	if err = json.Unmarshal(b, &c); err != nil {
		return nil, modkit.Bad("Invalid Maestro settings")
	}
	if err = c.validate(); err != nil {
		return nil, err
	}
	return m.queueState("maestro.json", c, func(err error) {
		if err != nil {
			return
		}
		m.applyConfig(c)
	})
}

func (m *maestro) applyConfig(c maestroSettings) {
	if c.Device != m.cfg.Device || c.Channel != m.cfg.Channel || c.LocalCC != m.cfg.LocalCC || c.PeerCC != m.cfg.PeerCC || c.Cross != m.cfg.Cross || c.CrossCC != m.cfg.CrossCC || !slices.Equal(c.DeckCC, m.cfg.DeckCC) {
		m.midi.close()
	}
	if c.Host != m.cfg.Host || c.Port != m.cfg.Port || c.MCPPort != m.cfg.MCPPort {
		m.catalogGeneration++
		m.catalog = maestroCatalog{}
		m.catalogAt = time.Time{}
		m.wakeCatalog()
		m.master = liveFeedback[int]{}
		m.dim.Global = 0
		m.smoke = smokeState{revision: m.smoke.revision}
	}
	m.cfg = c
	if !c.AutoStart || c.Host == "" {
		m.autoStartRetry = time.Time{}
	}
	m.clearClock()
	m.fault = ""
}

func (m *maestro) persistFollow() (<-chan error, error) {
	if m.storage.pending == "manual-show.json" {
		return nil, modkit.Bad("Wait for the show selection to save")
	}
	if m.takeoverID == "" && m.pendingShow == "" {
		m.resumeFollow()
		return nil, nil
	}
	if m.takeoverID == "" {
		m.applyFollow()
		return nil, nil
	}
	return m.queueState("manual-show.json", "", func(err error) {
		if err == nil {
			m.applyFollow()
		}
	})
}

func (m *maestro) applyFollow() {
	m.applyTakeover("")
	if beat, valid := m.phase(time.Now()); valid && m.cfg.Phrase > 0 {
		m.boundary = int((beat+float64(m.cfg.LeadMS)/1000*m.bpm/60)/float64(m.cfg.Phrase)) - 1
	}
	m.resumeFollow()
}
