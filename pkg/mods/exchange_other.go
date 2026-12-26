//go:build !linux

package mods

import "errors"

func exchangeDirs(a, b string) error { return errors.ErrUnsupported }
