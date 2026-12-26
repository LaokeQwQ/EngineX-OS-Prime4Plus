package webui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
)

// bandsFor is the heights and strengths of entries lo to hi for the style of the drawing player. The RGB style draws how loud the bands
// are, a quiet song lifted by the sum of its peaks; Denon and 3-Band draw each band beside its own peak.
func (w *engineWave) bandsFor(lo, hi int, rgb bool) (bands, colors []byte) {
	bands, colors = w.Bands[3*lo:3*hi], w.Colors[3*lo:3*hi]
	if w.RGB == rgb {
		return bands, colors
	}
	lift := 1.0
	if sum := w.Peaks[0] + w.Peaks[1] + w.Peaks[2]; sum > 0.05 && sum < 1 {
		lift = 1 / sum
	}
	var table [3][256]byte
	for c, peak := range w.Peaks {
		by := peak * lift
		if !rgb {
			if by <= 0 {
				continue // a band without a sound has no height
			}
			by = 1 / by
		}
		for v := range table[c] {
			table[c][v] = byte(math.Round(min(255, float64(v)*by)))
		}
	}
	turn := func(in []byte) []byte {
		out := bytes.Clone(in)
		for i := range out {
			out[i] = table[i%3][out[i]]
		}
		return out
	}
	return turn(bands), turn(colors)
}

const engineWaveHeight = 128 // of a picture, for a lane of 96 to 200 dots

// render draws entries lo to hi as Engine's own view does (Shader/WaveForm/WaveFormFBO.ps and WaveFormFBORGB.ps): mirrored about the middle,
// each band at its own height, low, then mid over it, then high, in the colour between its faded and its full one that its strength says;
// in the RGB style one body as high as the three together, in their mixed colour.
func (w *engineWave) render(lo, hi, width int, style shadowWaveStyle) ([]byte, error) {
	n := hi - lo
	if lo < 0 || n < 1 || 3*hi > len(w.Bands) || width < 1 || width > 2048 {
		return nil, fmt.Errorf("display: invalid render size/bands")
	}
	// One entry to either side too: a slope goes on into the next picture.
	first, last := max(0, lo-1), min(len(w.Bands)/3, hi+1)
	bands, colors := w.bandsFor(first, last, style.RGB)
	mean := func(in []byte, x int) (v [3]float64) { // of the entries of column x, which may be -1 or width
		from := lo + x*n/width
		to := max(from+1, lo+(x+1)*n/width)
		if x < 0 {
			from, to = lo-1, lo
		}
		from, to = min(max(from, first), last-1)-first, min(max(to, first+1), last)-first
		for i := from; i < to; i++ {
			for c := range 3 {
				v[c] += float64(in[3*i+c])
			}
		}
		for c := range 3 {
			v[c] /= 255 * float64(max(1, to-from))
		}
		return v
	}
	full, fade := linearColors(style.Colors), linearColors(style.Fade)
	layers := 3
	if style.RGB {
		layers = 1
	}
	heights := make([][3]float64, width+2)
	tint := func(x int) (layer [3][4]float64) {
		if style.RGB {
			_, layer[0] = rgbLayer(mean(bands, x), full, style)
			return layer
		}
		strength := engineStrengths(mean(colors, x))
		for c := range 3 {
			for k := range 4 {
				layer[c][k] = fade[c][k] + (full[c][k]-fade[c][k])*strength[c]
			}
		}
		return layer
	}
	for i := range heights {
		h := mean(bands, i-1)
		if style.RGB {
			heights[i], _ = rgbLayer(h, full, style)
		} else {
			heights[i] = engineBandHeights(h)
		}
	}
	const half = engineWaveHeight / 2
	const edge = 1.0 / half // the shader's soft edge: a dot to either side
	img := image.NewNRGBA(image.Rect(0, 0, width, engineWaveHeight))
	for x := range width {
		layer := tint(x)
		// The shader looks at seven places from the dot before to the one after, in a line from block to block: slopes are smooth.
		var taps [3][len(waveTaps)]float64
		var least, most [3]float64
		for c := range layers {
			left, mid, right := heights[x][c], heights[x+1][c], heights[x+2][c]
			least[c], most[c] = min(left, mid, right), max(left, mid, right)
			for i, t := range waveTaps {
				if t.at < 0 {
					taps[c][i] = mid + (mid-left)*t.at
				} else {
					taps[c][i] = mid + (right-mid)*t.at
				}
			}
		}
		var last [3]float64
		var dot color.NRGBA
		for r := range half { // from the middle outwards
			at := (float64(r) + 0.5) / half
			var cover [3]float64
			for c := range layers {
				switch {
				case at <= least[c]-edge:
					cover[c] = 1
				case at < most[c]+edge:
					for i, t := range waveTaps {
						v := min(1, max(0, (taps[c][i]-at+edge)/(2*edge)))
						cover[c] += t.weight * v * v * (3 - 2*v)
					}
				}
			}
			if cover == [3]float64{} {
				break
			}
			if r == 0 || cover != last {
				last, dot = cover, blendLayers(layer[:layers], cover[:layers], style.Dim)
			}
			img.SetNRGBA(x, half+r, dot)
			img.SetNRGBA(x, half-1-r, dot)
		}
	}
	var b bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img)
	return b.Bytes(), err
}

// waveTaps are the seven places of the shader and their weights.
var waveTaps = [7]struct{ at, weight float64 }{{-1, 1.0 / 64}, {-2.0 / 3, 3.0 / 32}, {-1.0 / 3, 15.0 / 64}, {0, 5.0 / 16}, {1.0 / 3, 15.0 / 64}, {2.0 / 3, 3.0 / 32}, {1, 1.0 / 64}}

func linearColors(in [3]color.NRGBA) (out [3][4]float64) {
	for c, v := range in {
		out[c] = [4]float64{float64(v.R) / 255, float64(v.G) / 255, float64(v.B) / 255, float64(v.A) / 255}
	}
	return out
}

// engineBandHeights is how high Engine draws the three bands of a block in the 3-Band and Denon styles: the low one as it is, mid and high on
// curves of their own, which its shader does not show. Measured in Engine 5.4.0 with 240 painted blocks, each to a two-hundredth of the lane:
// 0.5 is drawn as 0.5, 0.37 and 0.24.
func engineBandHeights(h [3]float64) [3]float64 {
	return [3]float64{h[0], min(1, 1.10*(math.Pow(4, h[1])-1)/3), min(1, 1.265*(math.Pow(18.3, h[2])-1)/17.3)}
}

// engineStrengths is how far each band's colour is from its faded one to its full one, by the strengths in the block. The low band's goes straight,
// the others on curves that end early (0.67 and 0.6); measured in the same way, to a hundredth.
func engineStrengths(s [3]float64) [3]float64 {
	return [3]float64{s[0], min(1, 0.0665*(math.Exp(4.15*s[1])-1)), min(1, 2.4924*(math.Exp(0.56*s[2])-1))}
}

// rgbLayer is WaveFormFBORGB.ps: the bands' colours by their share, more saturated, the louder the brighter.
func rgbLayer(h [3]float64, full [3][4]float64, style shadowWaveStyle) ([3]float64, [4]float64) {
	amp := h[0] + h[1] + h[2]
	if amp < 0.01 {
		return [3]float64{0}, [4]float64{0.5, 0.5, 0.5, 1} // the thin line of silence
	}
	var c [4]float64
	for band, v := range h {
		for k := range 3 {
			c[k] += v * full[band][k]
		}
	}
	sum := c[0] + c[1] + c[2] + 1e-5
	for k := range 3 {
		c[k] /= sum
	}
	gray := c[0]*0.299 + c[1]*0.587 + c[2]*0.114
	bright := math.Pow(amp, style.BrightAmp)*style.BrightGain + style.BrightFloor
	for k := range 3 {
		c[k] = min(1, max(0, (gray+(c[k]-gray)*style.Saturation)*bright))
	}
	c[3] = 1
	return [3]float64{min(1, amp*0.9)}, c
}

// blendLayers lays the layers over each other as the shader does, each covering its share of the dot.
func blendLayers(layers [][4]float64, cover []float64, dim float64) color.NRGBA {
	var sum [4]float64 // premultiplied
	for i, l := range layers {
		a := l[3] * cover[i]
		for k := range 3 {
			sum[k] = sum[k]*(1-a) + l[k]*a
		}
		sum[3] = sum[3]*(1-a) + a
	}
	if sum[3] <= 0 {
		return color.NRGBA{}
	}
	to := func(v float64) uint8 { return uint8(math.Round(min(1, max(0, v)) * 255)) }
	return color.NRGBA{to(sum[0] / sum[3] * dim), to(sum[1] / sum[3] * dim), to(sum[2] / sum[3] * dim), to(sum[3])}
}
