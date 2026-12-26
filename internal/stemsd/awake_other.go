//go:build !darwin && !linux && !windows

package stemsd

import "errors"

func holdAwake() (func(), error) { return nil, errors.New("no way to ask this system") }
