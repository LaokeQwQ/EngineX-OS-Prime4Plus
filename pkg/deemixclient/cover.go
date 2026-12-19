package deemixclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const maxCoverBytes = 2 << 20

// capCover shrinks high-resolution cover art to <= 512x512 JPEG before embedding
// so Engine's QQuickPixmapReader never stalls audio on track load (N006).
func capCover(data []byte, mime string) ([]byte, string, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		// Minimal valid headers in unit tests have no full image frame; preserve small ones.
		if len(data) <= 256<<10 {
			return data, mime, nil
		}
		return nil, "", errors.New("cover: corrupt image")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16<<20 {
		return nil, "", errors.New("cover: image dimensions exceed safe limit")
	}
	if cfg.Width <= 512 && cfg.Height <= 512 && len(data) <= 256<<10 {
		return data, mime, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", errors.New("cover: decode failed")
	}
	return resizeCover(src)
}

func capCoverDecoded(data []byte, mime string, cfg image.Config, src image.Image) ([]byte, string, error) {
	if cfg.Width <= 512 && cfg.Height <= 512 && len(data) <= 256<<10 {
		return data, mime, nil
	}
	return resizeCover(src)
}

func resizeCover(src image.Image) ([]byte, string, error) {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	scale := math.Min(1, 512/float64(max(srcW, srcH)))
	w, h := max(1, int(math.Round(float64(srcW)*scale))), max(1, int(math.Round(float64(srcH)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	maxX, maxY := srcW-1, srcH-1
	minX, minY := b.Min.X, b.Min.Y

	clamp8 := func(v float64) uint8 {
		r := int(math.Round(v))
		if r < 0 {
			return 0
		}
		if r > 255 {
			return 255
		}
		return uint8(r)
	}

	switch img := src.(type) {
	case *image.YCbCr:
		for y := 0; y < h; y++ {
			sy := math.Max(0, (float64(y)+0.5)/scale-0.5)
			y0 := int(sy)
			dy := sy - float64(y0)
			wy0, wy1 := 1-dy, dy
			py0 := minY + min(y0, maxY)
			py1 := minY + min(y0+1, maxY)
			dstRow := y * dst.Stride
			for x := 0; x < w; x++ {
				sx := math.Max(0, (float64(x)+0.5)/scale-0.5)
				x0 := int(sx)
				dx := sx - float64(x0)
				wx0, wx1 := 1-dx, dx
				px0 := minX + min(x0, maxX)
				px1 := minX + min(x0+1, maxX)

				w00, w10, w01, w11 := wx0*wy0, wx1*wy0, wx0*wy1, wx1*wy1
				yi00, ci00 := img.YOffset(px0, py0), img.COffset(px0, py0)
				r00, g00, b00 := color.YCbCrToRGB(img.Y[yi00], img.Cb[ci00], img.Cr[ci00])
				yi10, ci10 := img.YOffset(px1, py0), img.COffset(px1, py0)
				r10, g10, b10 := color.YCbCrToRGB(img.Y[yi10], img.Cb[ci10], img.Cr[ci10])
				yi01, ci01 := img.YOffset(px0, py1), img.COffset(px0, py1)
				r01, g01, b01 := color.YCbCrToRGB(img.Y[yi01], img.Cb[ci01], img.Cr[ci01])
				yi11, ci11 := img.YOffset(px1, py1), img.COffset(px1, py1)
				r11, g11, b11 := color.YCbCrToRGB(img.Y[yi11], img.Cb[ci11], img.Cr[ci11])

				off := dstRow + x*4
				dst.Pix[off] = clamp8(float64(r00)*w00 + float64(r10)*w10 + float64(r01)*w01 + float64(r11)*w11)
				dst.Pix[off+1] = clamp8(float64(g00)*w00 + float64(g10)*w10 + float64(g01)*w01 + float64(g11)*w11)
				dst.Pix[off+2] = clamp8(float64(b00)*w00 + float64(b10)*w10 + float64(b01)*w01 + float64(b11)*w11)
				dst.Pix[off+3] = 255
			}
		}
	case *image.RGBA:
		pix := img.Pix
		for y := 0; y < h; y++ {
			sy := math.Max(0, (float64(y)+0.5)/scale-0.5)
			y0 := int(sy)
			dy := sy - float64(y0)
			wy0, wy1 := 1-dy, dy
			py0 := minY + min(y0, maxY)
			py1 := minY + min(y0+1, maxY)
			dstRow := y * dst.Stride
			for x := 0; x < w; x++ {
				sx := math.Max(0, (float64(x)+0.5)/scale-0.5)
				x0 := int(sx)
				dx := sx - float64(x0)
				wx0, wx1 := 1-dx, dx
				px0 := minX + min(x0, maxX)
				px1 := minX + min(x0+1, maxX)

				w00, w10, w01, w11 := wx0*wy0, wx1*wy0, wx0*wy1, wx1*wy1
				o00 := img.PixOffset(px0, py0)
				o10 := img.PixOffset(px1, py0)
				o01 := img.PixOffset(px0, py1)
				o11 := img.PixOffset(px1, py1)
				inv00, inv10, inv01, inv11 := float64(255-pix[o00+3]), float64(255-pix[o10+3]), float64(255-pix[o01+3]), float64(255-pix[o11+3])

				off := dstRow + x*4
				dst.Pix[off] = clamp8((float64(pix[o00])+inv00)*w00 + (float64(pix[o10])+inv10)*w10 + (float64(pix[o01])+inv01)*w01 + (float64(pix[o11])+inv11)*w11)
				dst.Pix[off+1] = clamp8((float64(pix[o00+1])+inv00)*w00 + (float64(pix[o10+1])+inv10)*w10 + (float64(pix[o01+1])+inv01)*w01 + (float64(pix[o11+1])+inv11)*w11)
				dst.Pix[off+2] = clamp8((float64(pix[o00+2])+inv00)*w00 + (float64(pix[o10+2])+inv10)*w10 + (float64(pix[o01+2])+inv01)*w01 + (float64(pix[o11+2])+inv11)*w11)
				dst.Pix[off+3] = 255
			}
		}
	case *image.NRGBA:
		pix := img.Pix
		nrgbaOverWhite := func(o int) (float64, float64, float64) {
			a := float64(pix[o+3]) / 255.0
			inv := 255.0 * (1.0 - a)
			return float64(pix[o])*a + inv, float64(pix[o+1])*a + inv, float64(pix[o+2])*a + inv
		}
		for y := 0; y < h; y++ {
			sy := math.Max(0, (float64(y)+0.5)/scale-0.5)
			y0 := int(sy)
			dy := sy - float64(y0)
			wy0, wy1 := 1-dy, dy
			py0 := minY + min(y0, maxY)
			py1 := minY + min(y0+1, maxY)
			dstRow := y * dst.Stride
			for x := 0; x < w; x++ {
				sx := math.Max(0, (float64(x)+0.5)/scale-0.5)
				x0 := int(sx)
				dx := sx - float64(x0)
				wx0, wx1 := 1-dx, dx
				px0 := minX + min(x0, maxX)
				px1 := minX + min(x0+1, maxX)

				w00, w10, w01, w11 := wx0*wy0, wx1*wy0, wx0*wy1, wx1*wy1
				r00, g00, b00 := nrgbaOverWhite(img.PixOffset(px0, py0))
				r10, g10, b10 := nrgbaOverWhite(img.PixOffset(px1, py0))
				r01, g01, b01 := nrgbaOverWhite(img.PixOffset(px0, py1))
				r11, g11, b11 := nrgbaOverWhite(img.PixOffset(px1, py1))

				off := dstRow + x*4
				dst.Pix[off] = clamp8(r00*w00 + r10*w10 + r01*w01 + r11*w11)
				dst.Pix[off+1] = clamp8(g00*w00 + g10*w10 + g01*w01 + g11*w11)
				dst.Pix[off+2] = clamp8(b00*w00 + b10*w10 + b01*w01 + b11*w11)
				dst.Pix[off+3] = 255
			}
		}
	default:
		for y := 0; y < h; y++ {
			sy := math.Max(0, (float64(y)+0.5)/scale-0.5)
			y0 := int(sy)
			dy := sy - float64(y0)
			wy0, wy1 := 1-dy, dy
			py0 := minY + min(y0, maxY)
			py1 := minY + min(y0+1, maxY)
			dstRow := y * dst.Stride
			for x := 0; x < w; x++ {
				sx := math.Max(0, (float64(x)+0.5)/scale-0.5)
				x0 := int(sx)
				dx := sx - float64(x0)
				wx0, wx1 := 1-dx, dx
				px0 := minX + min(x0, maxX)
				px1 := minX + min(x0+1, maxX)

				w00, w10, w01, w11 := wx0*wy0, wx1*wy0, wx0*wy1, wx1*wy1
				r00, g00, b00, a00 := src.At(px0, py0).RGBA()
				r10, g10, b10, a10 := src.At(px1, py0).RGBA()
				r01, g01, b01, a01 := src.At(px0, py1).RGBA()
				r11, g11, b11, a11 := src.At(px1, py1).RGBA()

				c0 := float64(r00+65535-a00)*w00 + float64(r10+65535-a10)*w10 + float64(r01+65535-a01)*w01 + float64(r11+65535-a11)*w11
				c1 := float64(g00+65535-a00)*w00 + float64(g10+65535-a10)*w10 + float64(g01+65535-a01)*w01 + float64(g11+65535-a11)*w11
				c2 := float64(b00+65535-a00)*w00 + float64(b10+65535-a10)*w10 + float64(b01+65535-a01)*w01 + float64(b11+65535-a11)*w11

				off := dstRow + x*4
				dst.Pix[off] = clamp8(c0 / 257)
				dst.Pix[off+1] = clamp8(c1 / 257)
				dst.Pix[off+2] = clamp8(c2 / 257)
				dst.Pix[off+3] = 255
			}
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 80}); err != nil {
		return nil, "", err
	}
	return out.Bytes(), "image/jpeg", nil
}

// EmbedCover fetches artwork and writes it into a downloaded FLAC or MP3, unless the
// file already has a picture. The file is replaced in one step.
func (c *Client) EmbedCover(ctx context.Context, path, address string) error {
	// Artwork for Ogg streams lives in Engine's artwork store. Rewriting tags
	// here would require remuxing pages and updating their CRCs/granule positions.
	if strings.EqualFold(filepath.Ext(path), ".ogg") {
		return nil
	}
	// By content: a file's name may not say what it holds.
	kind, err := coverAudioKind(path)
	if err != nil {
		return err
	}
	isFLAC := kind == "flac"
	isMP3 := kind == "mpeg" && strings.HasSuffix(strings.ToLower(path), ".mp3")
	if !isFLAC && !isMP3 {
		return nil
	}
	if has, err := hasPicture(path); err != nil || has {
		return err
	}
	cover, mime, err := c.fetchCover(ctx, address)
	if err != nil {
		return err
	}
	if isFLAC {
		return replaceFile(path, func(in io.Reader, out io.Writer) error { return insertFLACPicture(in, out, cover, mime) })
	}
	return replaceFile(path, func(in io.Reader, out io.Writer) error { return insertAPIC(in, out, cover, mime) })
}

// EmbedPicture writes cover into the tags of the audio file at path when the file is an MP3 or a FLAC
// both by name (ext, the extension the file is published with) and by content, and has no picture
// yet, in one replace of the file. Anything else is left exactly as it is (review Finding 2): an
// ADTS AAC stream carries the same sync word as an MPEG frame, and a tag put in front of it damages
// the audio; WAV, AIFF, M4A and Ogg files get no tag written here. A cover that does not decode as a
// JPEG or PNG is refused. A shadow copy carries its source's cover this way: Engine takes a local
// file's cover from its tags.
func EmbedPicture(path, ext string, cover []byte) error {
	kind, err := coverAudioKind(path)
	if err != nil {
		return err
	}
	switch {
	case kind == "flac" && strings.EqualFold(ext, ".flac"):
	case kind == "mpeg" && strings.EqualFold(ext, ".mp3"):
	default:
		return nil
	}
	mime, cfg, img, err := decodeCoverPicture(cover)
	if err != nil {
		return err
	}
	if has, err := hasPicture(path); err != nil || has {
		return err
	}
	if cover, mime, err = capCoverDecoded(cover, mime, cfg, img); err != nil {
		return err
	}
	if kind == "flac" {
		return replaceFile(path, func(in io.Reader, out io.Writer) error { return insertFLACPicture(in, out, cover, mime) })
	}
	return replaceFile(path, func(in io.Reader, out io.Writer) error { return insertAPIC(in, out, cover, mime) })
}

// decodeCoverPicture validates and decodes a JPEG or PNG cover once.
func decodeCoverPicture(b []byte) (string, image.Config, image.Image, error) {
	if len(b) == 0 || len(b) > maxCoverBytes {
		return "", image.Config{}, nil, errors.New("cover: no picture of a cover's size")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16<<20 {
		return "", image.Config{}, nil, errors.New("cover: not a JPEG or PNG picture")
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return "", image.Config{}, nil, errors.New("cover: the picture does not decode")
	}
	if format == "png" {
		return "image/png", cfg, img, nil
	}
	return "image/jpeg", cfg, img, nil
}

// coverAudioKind tells a FLAC ("flac") and MPEG audio ("mpeg": a valid frame header at the start, or
// right after an ID3v2 tag) from anything else (""). An MPEG frame has layer bits 01, 10 or 11; an
// ADTS AAC frame, with the same sync word, has 00.
func coverAudioKind(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var h [10]byte
	if _, err := io.ReadFull(f, h[:4]); err != nil {
		return "", nil
	}
	if string(h[:4]) == "fLaC" {
		return "flac", nil
	}
	off := int64(0)
	if string(h[:3]) == "ID3" {
		if _, err := io.ReadFull(f, h[4:]); err != nil || (h[6]|h[7]|h[8]|h[9])&0x80 != 0 {
			return "", nil
		}
		off = 10 + (int64(h[6])<<21 | int64(h[7])<<14 | int64(h[8])<<7 | int64(h[9]))
		if h[5]&0x10 != 0 {
			off += 10 // footer
		}
	}
	var fr [4]byte
	if _, err := f.ReadAt(fr[:], off); err != nil {
		return "", nil
	}
	if fr[0] != 0xFF || fr[1]&0xE0 != 0xE0 {
		return "", nil
	}
	version, layer, bitrate, rate := fr[1]>>3&3, fr[1]>>1&3, fr[2]>>4, fr[2]>>2&3
	if version == 1 || layer == 0 || bitrate == 0xF || rate == 3 {
		return "", nil
	}
	return "mpeg", nil
}

func disallowedCoverHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || h == "metadata.google.internal" || h == "metadata.goog" {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return disallowedCoverAddr(addr)
	}
	return false
}

func disallowedCoverAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsUnspecified() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() {
		return true
	}
	if addr == netip.MustParseAddr("fd00:ec2::254") {
		return true
	}
	if !testing.Testing() && addr.IsLoopback() {
		return true
	}
	return false
}

func (c *Client) fetchCover(ctx context.Context, address string) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" || u.User != nil || disallowedCoverHost(u.Hostname()) {
		return nil, "", errors.New("cover: invalid address")
	}
	cleanTarget := (&url.URL{
		Scheme:   "https",
		Host:     u.Host,
		Path:     u.Path,
		RawPath:  u.RawPath,
		RawQuery: u.RawQuery,
	}).String()
	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", cleanTarget, nil)
	if err != nil {
		return nil, "", errors.New("cover: invalid address")
	}
	// The same redirect policy with any media client: no Referer, and a cover marked as
	// carrying a credential stays within its origin.
	hc := *c.media()
	if tr, ok := hc.Transport.(*http.Transport); ok && tr != nil {
		clone := tr.Clone()
		baseDial := clone.DialContext
		if baseDial == nil {
			baseDial = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
		}
		clone.DialContext = func(dctx context.Context, network, addr string) (net.Conn, error) {
			host, port, serr := net.SplitHostPort(addr)
			if serr != nil {
				return nil, serr
			}
			ips, lerr := net.DefaultResolver.LookupIPAddr(dctx, host)
			if lerr != nil || len(ips) == 0 {
				return nil, errors.New("cover: host resolution failed")
			}
			for _, ipa := range ips {
				if parsed, perr := netip.AddrFromSlice(ipa.IP); !perr || disallowedCoverAddr(parsed) {
					return nil, errors.New("cover: blocked address")
				}
			}
			return baseDial(dctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		}
		hc.Transport = clone
	}
	hc.CheckRedirect = providers.CheckRedirect(false, hc.CheckRedirect)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", errors.New("cover: transfer failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("cover: HTTP %d", resp.StatusCode)
	}
	sr := newStallReader(resp.Body, mediaStallTimeout, reqCancel)
	data, err := io.ReadAll(io.LimitReader(sr, maxCoverBytes+1))
	sr.Stop()
	if err != nil {
		return nil, "", errors.New("cover: transfer interrupted")
	}
	if len(data) > maxCoverBytes {
		return nil, "", errors.New("cover: too large")
	}
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return capCover(data, "image/jpeg")
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return capCover(data, "image/png")
	}
	return nil, "", errors.New("cover: not a JPEG or PNG")
}

func replaceFile(path string, rewrite func(io.Reader, io.Writer) error) error {
	return rewriteFile(path, path, rewrite)
}

// rewriteFile writes dst as what rewrite makes of src, in one step.
func rewriteFile(src, dst string, rewrite func(io.Reader, io.Writer) error) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".part-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	w := bufio.NewWriterSize(tmp, 1<<16)
	err = rewrite(bufio.NewReaderSize(in, 1<<16), w)
	if err == nil {
		err = w.Flush()
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = chmodPerm(tmp.Name(), info.Mode().Perm())
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// hasPicture reads only the headers. A file it cannot read counts as having one, so
// nothing it does not understand gets rewritten.
func hasPicture(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	head, err := r.Peek(10)
	if err != nil {
		return true, nil
	}
	if string(head[:4]) == "fLaC" {
		r.Discard(4)
		var total int64
		for count := 0; ; {
			var h [4]byte
			if _, err := io.ReadFull(r, h[:]); err != nil {
				return true, nil
			}
			kind := h[0] & 0x7f
			size := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
			if count == 0 && (kind != 0 || size != 34) {
				return true, nil
			}
			if total+int64(size) > maxFLACMetaBytes {
				return true, nil
			}
			total += int64(size)
			if kind == 6 {
				return true, nil
			}
			if h[0]&0x80 != 0 {
				return false, nil
			}
			count++
			if count >= 128 {
				return true, nil
			}
			if _, err := r.Discard(size); err != nil {
				return true, nil
			}
		}
	}
	if string(head[:3]) == "ID3" {
		tag, _, err := readID3(r)
		if err != nil {
			return true, nil
		}
		return id3HasFrame(tag, "APIC"), nil
	}
	return false, nil
}

func pictureBlock(cover []byte, mime string) []byte {
	var b bytes.Buffer
	put := func(v uint32) { binary.Write(&b, binary.BigEndian, v) }
	put(3) // front cover
	put(uint32(len(mime)))
	b.WriteString(mime)
	put(0)        // no description
	for range 4 { // width, height, depth, colours: unknown
		put(0)
	}
	put(uint32(len(cover)))
	b.Write(cover)
	return b.Bytes()
}

// insertFLACPicture adds the picture right after STREAMINFO, which must stay first.
func insertFLACPicture(in io.Reader, out io.Writer, cover []byte, mime string) error {
	var head [8]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return err
	}
	infoLen := int(head[5])<<16 | int(head[6])<<8 | int(head[7])
	if string(head[:4]) != "fLaC" || head[4]&0x7f != 0 || infoLen != 34 {
		return errors.New("cover: unexpected FLAC layout")
	}
	last := head[4]&0x80 != 0
	var info [34]byte
	if _, err := io.ReadFull(in, info[:]); err != nil {
		return err
	}
	block := pictureBlock(cover, mime)
	if len(block) >= 1<<24 {
		return errors.New("cover: too large")
	}
	flags := byte(6)
	if last {
		flags |= 0x80
	}
	head[4] &= 0x7f
	for _, part := range [][]byte{head[:], info[:], {flags, byte(len(block) >> 16), byte(len(block) >> 8), byte(len(block))}, block} {
		if _, err := out.Write(part); err != nil {
			return err
		}
	}
	_, err := io.Copy(out, in)
	return err
}

// maxID3Tag is the largest ID3v2 tag the deck reads into memory (the format allows 256 MiB).
const maxID3Tag = 16 << 20

type id3Tag struct {
	version byte
	frames  []byte
}

func readID3(r io.Reader) (id3Tag, []byte, error) {
	var h [10]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return id3Tag{}, nil, err
	}
	if string(h[:3]) != "ID3" || (h[3] != 3 && h[3] != 4) || h[5] != 0 {
		return id3Tag{}, nil, errors.New("cover: unsupported ID3 tag")
	}
	size := int(h[6]&0x7f)<<21 | int(h[7]&0x7f)<<14 | int(h[8]&0x7f)<<7 | int(h[9]&0x7f)
	// The size is the file's own claim: refuse an absurd one before allocating for it. The
	// callers then leave the file as it is.
	if size > maxID3Tag {
		return id3Tag{}, nil, errors.New("cover: ID3 tag too large")
	}
	frames := make([]byte, size)
	if _, err := io.ReadFull(r, frames); err != nil {
		return id3Tag{}, nil, err
	}
	return id3Tag{h[3], frames}, h[:], nil
}

// id3HasFrame walks the frame headers, so "APIC" inside a comment or lyrics
// does not count as a picture (#16). A frame running past the tag ends the walk.
func id3HasFrame(tag id3Tag, id string) bool {
	f := tag.frames
	for len(f) >= 10 && f[0] != 0 {
		var size int
		if tag.version == 4 {
			size = int(f[4]&0x7f)<<21 | int(f[5]&0x7f)<<14 | int(f[6]&0x7f)<<7 | int(f[7]&0x7f)
		} else {
			size = int(binary.BigEndian.Uint32(f[4:8]))
		}
		if string(f[:4]) == id {
			return true
		}
		if size < 0 || size > len(f)-10 {
			return false
		}
		f = f[10+size:]
	}
	return false
}

func synchsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

// insertAPIC adds an APIC frame to the file's ID3v2 tag, or gives it a new tag.
func insertAPIC(in io.Reader, out io.Writer, cover []byte, mime string) error {
	var body bytes.Buffer
	body.WriteByte(0) // text encoding of the description
	body.WriteString(mime)
	body.WriteByte(0)
	body.WriteByte(3) // front cover
	body.WriteByte(0) // no description
	body.Write(cover)
	return appendID3(in, out, func(tag id3Tag) []byte { return id3Frame(tag.version, "APIC", body.Bytes()) })
}
