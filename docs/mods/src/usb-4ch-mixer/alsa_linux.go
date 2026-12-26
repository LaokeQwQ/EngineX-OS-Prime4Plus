//go:build linux

package usb4ch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux UAPI ALSA PCM layouts from <sound/asound.h> (verified on Linux 6.18 armhf & arm64).
const (
	sndPcmAccessRWInterleaved = 3

	sndPcmFormatS16LE   = 2
	sndPcmFormatS24LE   = 6
	sndPcmFormatS32LE   = 10
	sndPcmFormatS24_3LE = 32

	sndPcmSubformatStd = 0

	sndPcmHwParamAccess     = 0
	sndPcmHwParamFormat     = 1
	sndPcmHwParamSubformat  = 2
	sndPcmHwParamFirstInt   = 8
	sndPcmHwParamChannels   = 10
	sndPcmHwParamRate       = 11
	sndPcmHwParamPeriodSize = 13
	sndPcmHwParamPeriods    = 15
	sndPcmHwParamBufferSize = 17

	sndIntervalFlagInteger = 1 << 2
)

type sndMask struct {
	Bits [8]uint32
}

type sndInterval struct {
	Min, Max uint32
	Flags    uint32
}

// sndPcmHwParams matches struct snd_pcm_hw_params (604 B on arm32, 608 B on arm64).
type sndPcmHwParams struct {
	Flags     uint32
	Masks     [8]sndMask
	Intervals [21]sndInterval
	Rmask     uint32
	Cmask     uint32
	Info      uint32
	Msbits    uint32
	RateNum   uint32
	RateDen   uint32
	FifoSize  uintptr
	Reserved  [64]byte
}

// sndPcmSwParams matches struct snd_pcm_sw_params (104 B on arm32, 136 B on arm64).
type sndPcmSwParams struct {
	TstampMode       int32
	PeriodStep       uint32
	SleepMin         uint32
	AvailMin         uintptr
	XferAlign        uintptr
	StartThreshold   uintptr
	StopThreshold    uintptr
	SilenceThreshold uintptr
	SilenceSize      uintptr
	Boundary         uintptr
	Proto            uint32
	TstampType       uint32
	Reserved         [56]byte
}

// sndXferi matches struct snd_xferi (12 B on arm32, 24 B on arm64).
type sndXferi struct {
	Result int
	Buf    uintptr
	Frames uintptr
}

func pcmIOCTL(dir, nr, size uintptr) uintptr {
	return dir<<30 | size<<16 | 'A'<<8 | nr
}

var (
	ioctlPcmPVersion = pcmIOCTL(2, 0x00, 4)
	ioctlPcmHwRefine = pcmIOCTL(3, 0x10, unsafe.Sizeof(sndPcmHwParams{}))
	ioctlPcmHwParams = pcmIOCTL(3, 0x11, unsafe.Sizeof(sndPcmHwParams{}))
	ioctlPcmSwParams = pcmIOCTL(3, 0x13, unsafe.Sizeof(sndPcmSwParams{}))
	ioctlPcmPrepare  = pcmIOCTL(0, 0x40, 0)
	ioctlPcmStart    = pcmIOCTL(0, 0x42, 0)
	ioctlPcmDrop     = pcmIOCTL(0, 0x43, 0)
	ioctlPcmWritei   = pcmIOCTL(1, 0x50, unsafe.Sizeof(sndXferi{}))
	ioctlPcmReadi    = pcmIOCTL(2, 0x51, unsafe.Sizeof(sndXferi{}))
)

func pcmIoctl(fd int, req uintptr, arg unsafe.Pointer) error {
	for {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
		runtime.KeepAlive(arg)
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		return nil
	}
}

func hwParamsAny() sndPcmHwParams {
	var p sndPcmHwParams
	for i := 0; i < 3; i++ {
		for j := 0; j < 8; j++ {
			p.Masks[i].Bits[j] = 0xffffffff
		}
	}
	for i := 0; i < 12; i++ {
		p.Intervals[i].Min = 0
		p.Intervals[i].Max = 0xffffffff
	}
	p.Rmask = 0xffffffff
	return p
}

func hwSetMask(p *sndPcmHwParams, param int, bit uint) {
	m := &p.Masks[param]
	for j := range m.Bits {
		m.Bits[j] = 0
	}
	m.Bits[bit/32] = 1 << (bit % 32)
}

func hwSetIntervalExact(p *sndPcmHwParams, param int, val uint32) {
	iv := &p.Intervals[param-sndPcmHwParamFirstInt]
	iv.Min = val
	iv.Max = val
	iv.Flags = sndIntervalFlagInteger
}

func hwGetInterval(p *sndPcmHwParams, param int) (uint32, uint32) {
	iv := &p.Intervals[param-sndPcmHwParamFirstInt]
	return iv.Min, iv.Max
}

// PCMDevice describes an ALSA USB audio card detected on the deck.
type PCMDevice struct {
	Card        int    `json:"card"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	USBID       string `json:"usbId"`
	Device      string `json:"device"` // e.g. "hw:3,0"
	HasPlayback bool   `json:"hasPlayback"`
	HasCapture  bool   `json:"hasCapture"`
	PlayChans   int    `json:"playChannels"`
	CapChans    int    `json:"capChannels"`
	IsDJM450    bool   `json:"isDjm450"`
}

// Errors of the real-time read/write paths, preallocated or plain values, so leaving a loop on
// an error allocates nothing on the audio thread either.
var (
	errPCMClosed      = errors.New("pcm closed")
	errPCMShortBuffer = errors.New("short pcm buffer")
)

// pcmLost reports that the device could not be prepared again after an xrun or a poll error.
type pcmLost struct{ errno error }

func (e pcmLost) Error() string { return "usb pcm lost: " + e.errno.Error() }
func (e pcmLost) Unwrap() error { return e.errno }

// PCMStream is an open ALSA playback or capture PCM device.
type PCMStream struct {
	fd           int
	playback     bool
	card         int
	device       int
	channels     int
	rate         int
	format       int
	sampleBytes  int
	periodFrames int
	bufferFrames int
	startFrames  int
	zeroBuf      []byte
	pollFds      [1]unix.PollFd
	closed       atomic.Bool
	xruns        atomic.Uint64
}

// FormatName returns a human-readable ALSA format label.
func FormatName(fmtID int) string {
	switch fmtID {
	case sndPcmFormatS24_3LE:
		return "S24_3LE"
	case sndPcmFormatS32LE:
		return "S32_LE"
	case sndPcmFormatS24LE:
		return "S24_LE"
	case sndPcmFormatS16LE:
		return "S16_LE"
	default:
		return fmt.Sprintf("FMT_%d", fmtID)
	}
}

func formatBytes(fmtID int) int {
	switch fmtID {
	case sndPcmFormatS24_3LE:
		return 3
	case sndPcmFormatS32LE, sndPcmFormatS24LE:
		return 4
	case sndPcmFormatS16LE:
		return 2
	default:
		return 0
	}
}

// OpenPCMPlayback opens /dev/snd/pcmC<card>D<dev>p for low-latency interleaved playback.
func OpenPCMPlayback(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (*PCMStream, error) {
	return openPCM(card, dev, true, channels, rate, format, wantPeriod, wantPeriods)
}

// OpenPCMCapture opens /dev/snd/pcmC<card>D<dev>c for low-latency interleaved capture,
// trying S24_3LE, S32_LE, and S16_LE in preference order if format == 0.
func OpenPCMCapture(card, dev, channels, rate, format, wantPeriod, wantPeriods int) (*PCMStream, error) {
	if format != 0 {
		return openPCM(card, dev, false, channels, rate, format, wantPeriod, wantPeriods)
	}
	var lastErr error
	for _, fm := range []int{sndPcmFormatS24_3LE, sndPcmFormatS32LE, sndPcmFormatS16LE} {
		st, err := openPCM(card, dev, false, channels, rate, fm, wantPeriod, wantPeriods)
		if err == nil {
			return st, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func openPCM(card, dev int, playback bool, channels, rate, format, wantPeriod, wantPeriods int) (*PCMStream, error) {
	suffix := "c"
	if playback {
		suffix = "p"
	}
	path := fmt.Sprintf("/dev/snd/pcmC%dD%d%s", card, dev, suffix)
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = unix.Close(fd)
		}
	}()

	var proto uint32
	if err := pcmIoctl(fd, ioctlPcmPVersion, unsafe.Pointer(&proto)); err != nil {
		return nil, fmt.Errorf("pcm pversion %s: %w", path, err)
	}

	hw := hwParamsAny()
	hwSetMask(&hw, sndPcmHwParamAccess, sndPcmAccessRWInterleaved)
	hwSetMask(&hw, sndPcmHwParamFormat, uint(format))
	hwSetMask(&hw, sndPcmHwParamSubformat, sndPcmSubformatStd)
	hwSetIntervalExact(&hw, sndPcmHwParamChannels, uint32(channels))
	hwSetIntervalExact(&hw, sndPcmHwParamRate, uint32(rate))
	if err := pcmIoctl(fd, ioctlPcmHwRefine, unsafe.Pointer(&hw)); err != nil {
		return nil, fmt.Errorf("hw_refine %s (%dch %dHz %s): %w", path, channels, rate, FormatName(format), err)
	}

	// Pick period size closest to wantPeriod within device limits.
	pMin, pMax := hwGetInterval(&hw, sndPcmHwParamPeriodSize)
	period := uint32(wantPeriod)
	if period < pMin {
		period = pMin
	}
	if period > pMax {
		period = pMax
	}
	hwSetIntervalExact(&hw, sndPcmHwParamPeriodSize, period)
	if err := pcmIoctl(fd, ioctlPcmHwRefine, unsafe.Pointer(&hw)); err != nil {
		// Fall back to device minimum period if exact size rejected.
		hw = hwParamsAny()
		hwSetMask(&hw, sndPcmHwParamAccess, sndPcmAccessRWInterleaved)
		hwSetMask(&hw, sndPcmHwParamFormat, uint(format))
		hwSetMask(&hw, sndPcmHwParamSubformat, sndPcmSubformatStd)
		hwSetIntervalExact(&hw, sndPcmHwParamChannels, uint32(channels))
		hwSetIntervalExact(&hw, sndPcmHwParamRate, uint32(rate))
		if err2 := pcmIoctl(fd, ioctlPcmHwRefine, unsafe.Pointer(&hw)); err2 != nil {
			return nil, fmt.Errorf("hw_refine retry %s: %w", path, err2)
		}
		pMin, _ = hwGetInterval(&hw, sndPcmHwParamPeriodSize)
		period = pMin
		hwSetIntervalExact(&hw, sndPcmHwParamPeriodSize, period)
		if err2 := pcmIoctl(fd, ioctlPcmHwRefine, unsafe.Pointer(&hw)); err2 != nil {
			return nil, fmt.Errorf("hw_refine period %s: %w", path, err2)
		}
	}

	nMin, nMax := hwGetInterval(&hw, sndPcmHwParamPeriods)
	periods := uint32(wantPeriods)
	if periods < nMin {
		periods = nMin
	}
	if periods > nMax {
		periods = nMax
	}
	hwSetIntervalExact(&hw, sndPcmHwParamPeriods, periods)
	if err := pcmIoctl(fd, ioctlPcmHwParams, unsafe.Pointer(&hw)); err != nil {
		return nil, fmt.Errorf("hw_params %s (period=%d periods=%d): %w", path, period, periods, err)
	}

	actualPeriod, _ := hwGetInterval(&hw, sndPcmHwParamPeriodSize)
	actualBuffer, _ := hwGetInterval(&hw, sndPcmHwParamBufferSize)
	if actualPeriod == 0 || actualBuffer == 0 {
		return nil, fmt.Errorf("invalid hw_params result on %s: period=%d buffer=%d", path, actualPeriod, actualBuffer)
	}

	var sw sndPcmSwParams
	sw.PeriodStep = 1
	sw.AvailMin = uintptr(actualPeriod)
	if playback {
		startThr := actualBuffer - actualPeriod
		if startThr < actualPeriod {
			startThr = actualPeriod
		}
		sw.StartThreshold = uintptr(startThr)
	} else {
		sw.StartThreshold = 1
	}
	sw.StopThreshold = uintptr(actualBuffer)
	sw.Proto = proto
	if err := pcmIoctl(fd, ioctlPcmSwParams, unsafe.Pointer(&sw)); err != nil {
		return nil, fmt.Errorf("sw_params %s: %w", path, err)
	}
	if err := pcmIoctl(fd, ioctlPcmPrepare, nil); err != nil {
		return nil, fmt.Errorf("prepare %s: %w", path, err)
	}

	var zeroBuf []byte
	startFrames := 0
	if playback {
		startFrames = int(sw.StartThreshold)
		if pad := startFrames - int(actualPeriod); pad > 0 {
			zeroBuf = make([]byte, pad*channels*formatBytes(format))
		}
	}
	cleanup = false
	return &PCMStream{
		fd:           fd,
		playback:     playback,
		card:         card,
		device:       dev,
		channels:     channels,
		rate:         rate,
		format:       format,
		sampleBytes:  formatBytes(format),
		periodFrames: int(actualPeriod),
		bufferFrames: int(actualBuffer),
		startFrames:  startFrames,
		zeroBuf:      zeroBuf,
	}, nil
}

func (s *PCMStream) PeriodFrames() int { return s.periodFrames }
func (s *PCMStream) BufferFrames() int { return s.bufferFrames }
func (s *PCMStream) Format() int       { return s.format }
func (s *PCMStream) Channels() int     { return s.channels }
func (s *PCMStream) Xruns() uint64     { return s.xruns.Load() }

// Close drops any active stream and closes the ALSA file descriptor.
func (s *PCMStream) Close() error {
	if s == nil || s.closed.Swap(true) {
		return nil
	}
	_ = pcmIoctl(s.fd, ioctlPcmDrop, nil)
	return unix.Close(s.fd)
}

// prefillSilence writes (startThreshold - period) frames of zero audio after XRUN prepare
// so ALSA starts from a full ring without sucking multiple periods out of upstream queues in 0.1 ms.
func (s *PCMStream) prefillSilence() {
	if len(s.zeroBuf) == 0 {
		return
	}
	frameBytes := s.channels * s.sampleBytes
	if frameBytes <= 0 {
		return
	}
	total := len(s.zeroBuf) / frameBytes
	written := 0
	for written < total {
		slice := s.zeroBuf[written*frameBytes:]
		x := sndXferi{
			Buf:    uintptr(unsafe.Pointer(&slice[0])),
			Frames: uintptr(total - written),
		}
		err := pcmIoctl(s.fd, ioctlPcmWritei, unsafe.Pointer(&x))
		runtime.KeepAlive(slice)
		if err != nil || x.Result <= 0 {
			return
		}
		written += x.Result
	}
}

// WriteFrames writes `frames` interleaved frames to a playback PCM, waiting via poll(50ms)
// so Close() or USB unplug never blocks forever. Automatically recovers from EPIPE/ESTRPIPE.
// It runs on the real-time ALSA writer thread: it allocates nothing on its normal path and blocks
// only in poll(2) and the write ioctl; stop is checked with an atomic load.
func (s *PCMStream) WriteFrames(buf []byte, frames int, stop *atomic.Bool) (int, error) {
	if s == nil || s.closed.Load() {
		return 0, errPCMClosed
	}
	frameBytes := s.channels * s.sampleBytes
	if frameBytes <= 0 || len(buf) < frames*frameBytes {
		return 0, errPCMShortBuffer
	}
	s.pollFds[0] = unix.PollFd{Fd: int32(s.fd), Events: unix.POLLOUT}
	written := 0
	for written < frames {
		if stop != nil && stop.Load() {
			return written, nil
		}
		if s.closed.Load() {
			return written, errPCMClosed
		}

		s.pollFds[0].Revents = 0
		n, perr := unix.Poll(s.pollFds[:], 50)
		if perr == unix.EINTR {
			continue
		}
		if perr != nil {
			return written, perr
		}
		if n == 0 {
			continue
		}
		if s.pollFds[0].Revents&(unix.POLLERR|unix.POLLNVAL|unix.POLLHUP) != 0 {
			if prepErr := pcmIoctl(s.fd, ioctlPcmPrepare, nil); prepErr != nil {
				return written, pcmLost{prepErr}
			}
			s.xruns.Add(1)
			s.prefillSilence()
			continue
		}

		rem := frames - written
		slice := buf[written*frameBytes:]
		x := sndXferi{
			Buf:    uintptr(unsafe.Pointer(&slice[0])),
			Frames: uintptr(rem),
		}
		err := pcmIoctl(s.fd, ioctlPcmWritei, unsafe.Pointer(&x))
		runtime.KeepAlive(slice)
		if err == nil {
			if x.Result > 0 {
				written += x.Result
			}
			continue
		}
		if errors.Is(err, syscall.EAGAIN) {
			continue
		}
		if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ESTRPIPE) {
			s.xruns.Add(1)
			if prepErr := pcmIoctl(s.fd, ioctlPcmPrepare, nil); prepErr != nil {
				return written, pcmLost{prepErr}
			}
			s.prefillSilence()
			continue
		}
		return written, err
	}
	return written, nil
}

// ReadFrames reads up to `frames` interleaved frames from a capture PCM with 50 ms poll timeout.
// Like WriteFrames it allocates nothing on its normal path and blocks only in poll(2) and ioctl.
func (s *PCMStream) ReadFrames(buf []byte, frames int, stop *atomic.Bool) (int, error) {
	if s == nil || s.closed.Load() {
		return 0, errPCMClosed
	}
	frameBytes := s.channels * s.sampleBytes
	if frameBytes <= 0 || len(buf) < frames*frameBytes {
		return 0, errPCMShortBuffer
	}
	// Ensure capture is started if not yet running.
	_ = pcmIoctl(s.fd, ioctlPcmStart, nil)

	for {
		if stop != nil && stop.Load() {
			return 0, nil
		}
		if s.closed.Load() {
			return 0, errPCMClosed
		}
		s.pollFds[0] = unix.PollFd{Fd: int32(s.fd), Events: unix.POLLIN}
		pfd := s.pollFds[:]
		n, err := unix.Poll(pfd, 50)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if pfd[0].Revents&(unix.POLLERR|unix.POLLNVAL|unix.POLLHUP) != 0 {
			if prepErr := pcmIoctl(s.fd, ioctlPcmPrepare, nil); prepErr != nil {
				return 0, pcmLost{prepErr}
			}
			_ = pcmIoctl(s.fd, ioctlPcmStart, nil)
			s.xruns.Add(1)
			continue
		}

		x := sndXferi{
			Buf:    uintptr(unsafe.Pointer(&buf[0])),
			Frames: uintptr(frames),
		}
		err = pcmIoctl(s.fd, ioctlPcmReadi, unsafe.Pointer(&x))
		runtime.KeepAlive(buf)
		if err == nil {
			return x.Result, nil
		}
		if errors.Is(err, syscall.EAGAIN) {
			continue
		}
		if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ESTRPIPE) {
			s.xruns.Add(1)
			if prepErr := pcmIoctl(s.fd, ioctlPcmPrepare, nil); prepErr != nil {
				return 0, pcmLost{prepErr}
			}
			_ = pcmIoctl(s.fd, ioctlPcmStart, nil)
			continue
		}
		return 0, err
	}
}

// DiscoverUSBDevices inspects /proc/asound/cards, /proc/asound/cardN/stream0 and sysfs USB IDs.
func DiscoverUSBDevices() []PCMDevice {
	data, err := os.ReadFile("/proc/asound/cards")
	if err != nil {
		return nil
	}
	var out []PCMDevice
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		brOpen := strings.IndexByte(line, '[')
		brClose := strings.Index(line, "]:")
		if brOpen < 0 || brClose <= brOpen {
			continue
		}
		cardNum, err := strconv.Atoi(strings.TrimSpace(line[:brOpen]))
		if err != nil {
			continue
		}
		cardID := strings.TrimSpace(line[brOpen+1 : brClose])
		rest := strings.TrimSpace(line[brClose+2:])
		low := strings.ToLower(line)
		// Exclude built-in deck devices & display/controller USB MIDI interfaces.
		if strings.Contains(low, "jp07") || strings.Contains(low, "rockchip") ||
			strings.Contains(low, "wheel display") || strings.Contains(low, "prime controller") ||
			strings.Contains(low, "uac2gadget") || strings.Contains(low, "uac2_gadget") ||
			strings.Contains(low, "loopback") {
			continue
		}
		if !strings.Contains(low, "usb-audio") {
			continue
		}
		name := strings.TrimPrefix(rest, "USB-Audio - ")
		usbID := readCardUSBID(cardNum)
		playCh, capCh := parseStream0Channels(fmt.Sprintf("/proc/asound/card%d/stream0", cardNum))
		_, pErr := os.Stat(fmt.Sprintf("/dev/snd/pcmC%dD0p", cardNum))
		_, cErr := os.Stat(fmt.Sprintf("/dev/snd/pcmC%dD0c", cardNum))
		hasP := pErr == nil
		hasC := cErr == nil
		if !hasP && !hasC {
			continue
		}
		isDJM := strings.EqualFold(usbID, "2b73:0013") || strings.Contains(strings.ToLower(name), "djm-450")
		out = append(out, PCMDevice{
			Card:        cardNum,
			ID:          cardID,
			Name:        name,
			USBID:       usbID,
			Device:      fmt.Sprintf("hw:%d,0", cardNum),
			HasPlayback: hasP,
			HasCapture:  hasC,
			PlayChans:   playCh,
			CapChans:    capCh,
			IsDJM450:    isDJM,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDJM450 != out[j].IsDJM450 {
			return out[i].IsDJM450
		}
		return out[i].Card < out[j].Card
	})
	return out
}

func readCardUSBID(card int) string {
	dir, err := filepath.EvalSymlinks(fmt.Sprintf("/sys/class/sound/card%d/device", card))
	if err != nil {
		return ""
	}
	for depth := 0; depth < 4; depth++ {
		vb, err1 := os.ReadFile(filepath.Join(dir, "idVendor"))
		pb, err2 := os.ReadFile(filepath.Join(dir, "idProduct"))
		if err1 == nil && err2 == nil {
			return strings.ToLower(strings.TrimSpace(string(vb)) + ":" + strings.TrimSpace(string(pb)))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func parseStream0Channels(path string) (playMax, capMax int) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	section := ""
	for _, line := range strings.Split(string(b), "\n") {
		trim := strings.TrimSpace(line)
		switch trim {
		case "Playback:":
			section = "p"
		case "Capture:":
			section = "c"
		default:
			if strings.HasPrefix(trim, "Channels:") {
				n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(trim, "Channels:")))
				if err == nil {
					if section == "p" && n > playMax {
						playMax = n
					} else if section == "c" && n > capMax {
						capMax = n
					}
				}
			}
		}
	}
	return playMax, capMax
}
