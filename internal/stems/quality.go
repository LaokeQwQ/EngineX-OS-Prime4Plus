package stems

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Stems quality (#507). A LAN or Server renderer running htdemucs can offer two qualities: Standard (htdemucs, the
// default) and High (htdemucs_ft, Demucs' fine-tuned bag of four models: cleaner stems, about four times the work).
//
// Protocol, version 1, every part optional:
//   - /healthz: "quality": ["standard"] or ["standard","high"], and "quality_protocol": 1. A renderer lists high
//     only when the htdemucs_ft weights are installed on it (it never downloads them for a render).
//   - The deck asks with the request header X-Stems-Quality: high, and only when the renderer listed high.
//   - The renderer names the model it renders with in the response header X-Stems-Model.
//
// An older renderer ignores the request header and sends no model header: the deck renders Standard there and
// keeps its standard limits. A newer renderer that gets no quality header (an older deck) renders Standard.
const (
	QualityHeader   = "X-Stems-Quality"
	ModelHeader     = "X-Stems-Model"
	QualityProtocol = 1

	QualityStandard = "standard"
	QualityHigh     = "high"

	ModelStandard = "htdemucs"
	ModelHigh     = "htdemucs_ft"
)

// NormalizeQuality maps a setting or header value to standard or high; anything unknown is standard.
func NormalizeQuality(q string) string {
	if strings.EqualFold(strings.TrimSpace(q), QualityHigh) {
		return QualityHigh
	}
	return QualityStandard
}

// OffersQuality reports whether a renderer's /healthz quality list includes q.
func OffersQuality(list []string, q string) bool {
	return slices.Contains(list, NormalizeQuality(q))
}

// modelPace is how many times the standard model's work one window of model takes: htdemucs_ft runs four models.
// The deck's startup and stall limits are multiplied by it, so a High render that is still delivering stems is not
// handed to the deck's own separator, while a renderer that stops delivering is still given up.
func modelPace(model string) int {
	if strings.TrimSpace(model) == ModelHigh {
		return 4
	}
	return 1
}

// paced scales a limit by the model's pace.
func paced(limit time.Duration, model string) time.Duration {
	return limit * time.Duration(modelPace(model))
}

// QualityChoice carries a deck's quality request into Proxy and the model the renderer answered back out of it.
type QualityChoice struct {
	Want  string // QualityHigh to ask for High; anything else asks for nothing (Standard)
	Model string // set by Proxy from X-Stems-Model; empty when the renderer did not say (an older renderer)
}

type qualityKey struct{}

// WithQuality attaches a quality choice to the context Proxy is called with.
func WithQuality(ctx context.Context, c *QualityChoice) context.Context {
	if c == nil {
		return ctx
	}
	return context.WithValue(ctx, qualityKey{}, c)
}

func qualityFrom(ctx context.Context) *QualityChoice {
	c, _ := ctx.Value(qualityKey{}).(*QualityChoice)
	return c
}

// sessionModel picks the model a renderer session runs with: High only when asked and offered.
func sessionModel(header string, offered []string) string {
	if NormalizeQuality(header) == QualityHigh && OffersQuality(offered, QualityHigh) {
		return ModelHigh
	}
	return ModelStandard
}

// cleanModel keeps a model name from a header short and printable for logs and receipts.
func cleanModel(m string) string {
	m = strings.TrimSpace(m)
	if len(m) > 32 {
		m = m[:32]
	}
	for _, r := range m {
		if !(r == '_' || r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return ""
		}
	}
	return m
}

// offeredQualities keeps a renderer's /healthz quality list only under a quality protocol this deck speaks (1 or
// later: later versions keep the version-1 meaning of the list and the two headers), and only the names it knows.
func offeredQualities(list []string, protocol int) []string {
	if protocol < QualityProtocol {
		return nil
	}
	var out []string
	for _, q := range list {
		if (q == QualityStandard || q == QualityHigh) && !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	return out
}
