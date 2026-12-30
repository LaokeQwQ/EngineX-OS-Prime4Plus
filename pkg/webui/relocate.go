package webui

// Relocate Missing Tracks (#74): POST /api/relocate (console login) and
// POST /v1/enginex/relocate (the deck itself). A request that does not say
// dryRun:false only previews; applying backs m.db up first (enginedb.Relocate).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

type relocateRequest struct {
	DryRun *bool           `json:"dryRun"`
	Drive  string          `json:"drive"` // one drive by name; empty means every drive with an Engine Library
	Mount  mountParam      `json:"mount"`
	Drives relocateTargets `json:"drives"`
}

type relocateTargets []struct {
	Name  string `json:"name"`
	Mount string `json:"mount"`
}

// Only omission means "all". Even null must not widen a selection.
func (d *relocateTargets) UnmarshalJSON(b []byte) error {
	type list relocateTargets
	if string(b) == "null" {
		return errors.New("missing relocation targets")
	}
	return json.Unmarshal(b, (*list)(d))
}

type relocateDrive struct {
	Name  string `json:"name"`
	Mount string `json:"mount"`
	enginedb.RelocateResult
	Error string `json:"error,omitempty"`
}

func (s *Server) relocate(w http.ResponseWriter, r *http.Request) {
	s.relocateWith(w, r, enginedb.Relocate)
}

func (s *Server) relocateWith(w http.ResponseWriter, r *http.Request, run func(context.Context, enginedb.RelocateOptions) (enginedb.RelocateResult, error)) {
	var in relocateRequest
	if !input(w, r, &in) {
		return
	}
	dry := in.DryRun == nil || *in.DryRun
	drives := s.drives()
	// Validate the entire preview before changing even the first drive.
	var selected map[string]string
	if in.Drives != nil || in.Mount.value != nil {
		selected = make(map[string]string)
		if in.Mount.value != nil {
			if in.Drive == "" || in.Drives != nil {
				refuseChangedDrive(w)
				return
			}
			selected[in.Drive] = *in.Mount.value
		}
		for _, target := range in.Drives {
			if _, dup := selected[target.Name]; dup || in.Drive != "" {
				refuseChangedDrive(w)
				return
			}
			selected[target.Name] = target.Mount
		}
		found := 0
		for _, d := range drives {
			if m, ok := selected[d.name]; ok && m != "" && m == s.mountOf(d.root) {
				found++
			}
		}
		if found != len(selected) {
			refuseChangedDrive(w)
			return
		}
	}
	// Older callers omit mount. Capture the known marks before any drive work.
	var initial map[string]string
	if selected == nil {
		initial = make(map[string]string, len(drives))
		for _, d := range drives {
			if m := s.mountOf(d.root); m != "" {
				initial[d.name] = m
			}
		}
	}
	out := []relocateDrive{}
	for _, d := range drives {
		if in.Drive != "" && in.Drive != d.name {
			continue
		}
		ctx := r.Context()
		mount := s.mountOf(d.root)
		var err error
		if selected != nil {
			want, ok := selected[d.name]
			if !ok {
				continue
			}
			ctx, err = s.guardMount(ctx, d.root, &want)
		} else if want, ok := initial[d.name]; ok {
			ctx, err = s.guardMount(ctx, d.root, &want)
		}
		var res enginedb.RelocateResult
		if err == nil {
			res, err = run(ctx, enginedb.RelocateOptions{Root: d.root, DryRun: dry})
		}
		if errors.Is(err, errDriveChanged) {
			if len(out) == 0 {
				refuseChangedDrive(w)
				return
			}
			out = append(out, relocateDrive{Name: d.name, Mount: mount, Error: "This drive was removed or changed. Remaining drives were not processed."})
			break
		}
		item := relocateDrive{Name: d.name, Mount: mount, RelocateResult: res}
		if err != nil {
			item.Error = err.Error()
		}
		out = append(out, item)
	}
	if in.Drive != "" && len(out) == 0 {
		fail(w, 404, errors.New("no Engine Library on that drive"))
		return
	}
	respond(w, map[string]any{"dryRun": dry, "drives": out})
}
