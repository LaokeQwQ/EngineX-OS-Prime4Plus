package webui

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// portableAudioStem receives a cleaned stem and a byte budget excluding
// the extension, any sidecar and the numeric suffix used for collisions.
func portableAudioStem(stem string, budget int) string {
	if budget <= 0 {
		return ""
	}
	stem = strings.Trim(norm.NFC.String(stem), ". ")
	// Windows also reserves device names followed by one or more dots.
	first, _, _ := strings.Cut(stem, ".")
	switch strings.ToUpper(strings.TrimSpace(first)) {
	case "CON", "NUL", "AUX", "PRN",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		stem = "_" + stem
	}
	if len(stem) > budget {
		for budget > 0 && !utf8.RuneStart(stem[budget]) {
			budget--
		}
		stem = strings.TrimRight(stem[:budget], ". ")
	}
	return stem
}
