//go:build !linux

package usb4ch

import (
	"errors"
	"sync/atomic"
)

const (
	sndPcmFormatS16LE   = 2
	sndPcmFormatS24LE   = 6
	sndPcmFormatS32LE   = 10
	sndPcmFormatS24_3LE = 32
)

// PCMDevice describes an ALSA USB audio card.
type PCMDevice struct {
	Card        int    `json:"card"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	USBID       string `json:"usbId"`
	Device      string `json:"device"`
	HasPlayback bool   `json:"hasPlayback"`
	HasCapture  bool   `json:"hasCapture"`
	PlayChans   int    `json:"playChannels"`
	CapChans    int    `json:"capChannels"`
	IsDJM450    bool   `json:"isDjm450"`
}

// PCMStream is a stub on non-Linux build hosts.
type PCMStream struct{}

func FormatName(fmtID int) string {
	switch fmtID {
	case sndPcmFormatS24_3LE:
		return "S24_3LE"
	case sndPcmFormatS32LE:
		return "S32_LE"
	case sndPcmFormatS16LE:
		return "S16_LE"
	default:
		return "UNKNOWN"
	}
}

func OpenPCMPlayback(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (*PCMStream, error) {
	return nil, errors.New("ALSA PCM requires Linux")
}

func OpenPCMCapture(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (*PCMStream, error) {
	return nil, errors.New("ALSA PCM requires Linux")
}

func (s *PCMStream) PeriodFrames() int { return 128 }
func (s *PCMStream) BufferFrames() int { return 512 }
func (s *PCMStream) Format() int       { return sndPcmFormatS24_3LE }
func (s *PCMStream) Channels() int     { return 8 }
func (s *PCMStream) Xruns() uint64     { return 0 }
func (s *PCMStream) Close() error      { return nil }
func (s *PCMStream) WriteFrames(buf []byte, frames int, stop *atomic.Bool) (int, error) {
	return 0, errors.New("ALSA PCM requires Linux")
}
func (s *PCMStream) ReadFrames(buf []byte, frames int, stop *atomic.Bool) (int, error) {
	return 0, errors.New("ALSA PCM requires Linux")
}
func DiscoverUSBDevices() []PCMDevice { return nil }
