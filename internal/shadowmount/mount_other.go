//go:build !linux

package shadowmount

import (
	"errors"
	"os"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/apfsro"
)

const MapperPrefix = "enginex-apfs-"

var errLinux = errors.New("shadowmount: mounting needs Linux (loop, device-mapper, ext4)")

type Config struct {
	Source, Target, MetaDir string
	Timeout                 time.Duration
	ReserveBytes            int64
	NoExec                  bool
	Limits                  apfsro.Limits
}

type Mounted struct {
	Report       Report
	Major, Minor uint32
}

func Mount(Config) (*Mounted, error)    { return nil, errLinux }
func (m *Mounted) StillMounted() bool   { return false }
func (m *Mounted) Wait(<-chan struct{}) {}
func Cleanup() ([]string, error)        { return nil, errLinux }

// Scan reads the volume and plans its shadow file system. Images only: no block devices here.
func Scan(source string, lim apfsro.Limits) (*Report, error) {
	f, err := os.Open(source)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	rep := &Report{}
	t0 := time.Now()
	vol, err := apfsro.Open(f, st.Size(), lim)
	if err != nil {
		return nil, err
	}
	rep.ScanMs = time.Since(t0).Milliseconds()
	im, err := Plan(vol, time.Now())
	if err != nil {
		return nil, err
	}
	fill(rep, vol, im.Layout())
	return rep, nil
}
