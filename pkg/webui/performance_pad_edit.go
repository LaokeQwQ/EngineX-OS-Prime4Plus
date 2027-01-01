package webui

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// The screen edits one physical pad; the browser and scene editor keep their
// full-list contract. A zero pad means this request is not a single edit.
type performancePadEdit struct {
	pad int
	job string
}

func parsePerformancePadEdit(r *http.Request, q url.Values, queryErr error) (performancePadEdit, int) {
	// ParseQuery can discard the bad pair and leave just the mode change.
	if queryErr != nil && strings.Contains(r.URL.RawQuery, "customPad") {
		return performancePadEdit{}, http.StatusBadRequest
	}
	for key, values := range q {
		if key == "customPads" || key == "customPadsSplit" {
			continue
		}
		suffix, ok := strings.CutPrefix(key, "customPad")
		if !ok {
			continue
		}
		// The gateway already limits /v1 to the local deck.
		if r.Method != http.MethodPost || r.URL.Path != "/v1/enginex/ui" || imagePrefix(deviceCompatible()) != "PRIME4PLUS" {
			return performancePadEdit{}, http.StatusForbidden
		}
		// scCall sends a query and no body. Do not merge a second edit or
		// a bank change, even if both sources seem to agree.
		pad, err := strconv.Atoi(suffix)
		if queryErr != nil || r.ContentLength != 0 || len(r.TransferEncoding) != 0 ||
			err != nil || pad < 1 || pad > len(uiCustomPadDefaults) || strconv.Itoa(pad) != suffix ||
			len(values) != 1 || !slices.Contains(uiCustomPadJobs, values[0]) || len(q) > 2 {
			return performancePadEdit{}, http.StatusBadRequest
		}
		// One explicit CUSTOM slot may be enabled in the same transaction.
		for other, vals := range q {
			if other != key && (!slices.Contains([]string{"padModeSlot1", "padModeSlot2", "padModeSlot3", "padModeSlot4"}, other) ||
				len(vals) != 1 || vals[0] != "CUSTOM") {
				return performancePadEdit{}, http.StatusBadRequest
			}
		}
		return performancePadEdit{pad: pad, job: values[0]}, 0
	}
	return performancePadEdit{}, 0
}

// Apply under uiMu to the latest saved list, not the screen's last poll.
// In shared mode the hidden right bank must survive even a left-bank edit.
func (e performancePadEdit) apply(v *uiSettings) bool {
	if e.pad == 0 {
		return true
	}
	if len(v.CustomPads) != len(uiCustomPadDefaults) || (e.pad > 8 && !v.CustomPadsSplit) {
		return false
	}
	v.CustomPads = slices.Clone(v.CustomPads)
	v.CustomPads[e.pad-1] = e.job
	return true
}
