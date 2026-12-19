package webui

import (
	"context"
	"io"
	"math"
	"net/http"
	"os"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

const (
	maxPreviewBytes = 1 << 20
	// A shorter clip gives no usable tempo.
	minPreviewSeconds = 10
)

// previewClient fetches a preview clip, a public URL a service handed out, under the
// providers' redirect rule: no redirect carries a Referer (a preview URL can be signed).
var previewClient = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 10 * time.Second
	return &http.Client{Timeout: 30 * time.Second, Transport: t, CheckRedirect: providers.CheckRedirect(false, nil)}
}()

// previewHTTPClient is the bounded client PreviewAnalyzer uses: it has an overall and
// a response-header timeout, so a stalled preview host cannot hold a BPM job (S24).
var previewHTTPClient = previewClient

// PreviewAnalyzer estimates tempo and key from a short public preview clip using streaming
// BeatGridX + streaming Key under the same resource guard as full analysis. Nothing is kept
// once it returns.
func PreviewAnalyzer(guard *resourceguard.Guard) func(context.Context, string) providers.BPMInfo {
	return func(ctx context.Context, address string) providers.BPMInfo {
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return providers.BPMInfo{}
		}
		resp, err := previewHTTPClient.Do(req)
		if err != nil {
			return providers.BPMInfo{}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return providers.BPMInfo{}
		}
		f, err := os.CreateTemp("", "bpm-preview-*.audio")
		if err != nil {
			return providers.BPMInfo{}
		}
		defer os.Remove(f.Name())
		_, err = io.Copy(f, io.LimitReader(resp.Body, maxPreviewBytes))
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return providers.BPMInfo{}
		}
		var info providers.BPMInfo
		guard.Run(ctx, func(t *resourceguard.Throttle) error {
			stream, serr := analyzer.OpenStream(f.Name(), t)
			if serr != nil {
				_, res, aerr := analyzer.AnalyzeFile(f.Name(), analyzer.Options{Ticker: t})
				if aerr == nil && res.Duration >= minPreviewSeconds {
					info = providers.BPMInfo{BPM: res.BPM, Key: res.Key.Camelot}
				}
				return aerr
			}
			defer func() {
				if stream != nil {
					_ = stream.Close()
				}
			}()
			var tick func() error
			if t != nil {
				tick = t.Tick
			}
			sa, saErr := beatgrid.NewStreamAnalyzer(stream.SampleRate(), beatgrid.Options{
				Tick:    tick,
				NoOnset: true,
			})
			var onChunk func([]float32) error
			if saErr == nil {
				defer sa.Close()
				onChunk = sa.Push
			}
			res, _, aerr := analyzer.AnalyzeStream(stream, analyzer.StreamAnalyzeOptions{
				Ticker:  t,
				OnChunk: onChunk,
			})
			if aerr != nil {
				return aerr
			}
			cerr := stream.Close()
			stream = nil
			if cerr != nil {
				return cerr
			}
			if res.Duration < minPreviewSeconds {
				return nil
			}
			if sa != nil {
				if bgRes, berr := sa.Finish(); berr == nil && bgRes != nil && bgRes.Grid.BPM > 0 && !math.IsInf(bgRes.Grid.BPM, 0) {
					info = providers.BPMInfo{BPM: math.Round(bgRes.Grid.BPM*100) / 100, Key: res.Key.Camelot}
					return nil
				}
			}
			if _, dspRes, derr := analyzer.AnalyzeFile(f.Name(), analyzer.Options{Ticker: t}); derr == nil && dspRes.Duration >= minPreviewSeconds {
				info = providers.BPMInfo{BPM: dspRes.BPM, Key: dspRes.Key.Camelot}
			}
			return nil
		})
		return info
	}
}
