//go:build !linux

package webui

import "testing"

// dropPageCache is Linux only (posix_fadvise); elsewhere the cold benchmark reads from the page cache.
func dropPageCache(*testing.B, string) {}
