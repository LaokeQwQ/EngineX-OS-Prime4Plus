package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

var errDriveChanged = errors.New("This drive has been taken out or changed in the meantime. Nothing was done.")

// A JSON null is an explicit, invalid mount. A plain *string would treat
// it like an older client omitting the field and allow a write by name.
type mountParam struct{ value *string }

func (m *mountParam) UnmarshalJSON(b []byte) error {
	m.value = new(string)
	return json.Unmarshal(b, m.value)
}

// Absence is for older clients. An empty or repeated mount is never permission
// to act by name alone.
func queryMount(q url.Values) *string {
	values, ok := q["mount"]
	if !ok {
		return nil
	}
	if len(values) != 1 {
		return new(string)
	}
	return &values[0]
}

func (s *Server) mountOf(root string) string {
	if data := s.internalDataRoot(); data != "" {
		if a, err := os.Lstat(data); err == nil && a.IsDir() {
			if b, err := os.Lstat(root); err == nil && os.SameFile(a, b) {
				return "internal"
			}
		}
	}
	return driveMount(root)
}

// Check on receipt (including a missing drive), then again inside the volume
// lock. A scan or a wait for another writer can take seconds.
func (s *Server) guardMount(ctx context.Context, root string, mount *string) (context.Context, error) {
	if mount == nil {
		return ctx, nil
	}
	check := func() error {
		if *mount == "" || root == "" || s.mountOf(root) != *mount {
			return errDriveChanged
		}
		return nil
	}
	if err := check(); err != nil {
		return ctx, err
	}
	return rbstate.WithMountCheck(ctx, check), nil
}

func refuseChangedDrive(w http.ResponseWriter) {
	fail(w, http.StatusConflict, errDriveChanged)
}
