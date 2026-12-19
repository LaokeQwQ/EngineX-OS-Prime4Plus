//go:build !linux && !darwin

package history

import (
	"errors"
	"os"
)

func lockDir(*os.File) (int, error) {
	return 0, errors.New("durable history locking unsupported on this platform")
}
