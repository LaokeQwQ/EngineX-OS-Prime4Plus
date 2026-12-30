//go:build !linux

package webui

import "os"

func dropRoot(f *os.File) string { return f.Name() }
func sameDropMount(f *os.File, mount string) bool {
	return mount == "internal" || driveMount(f.Name()) == mount
}

// Developer machines without statx use the root's device and inode.
func driveMount(path string) string { return stemsMountInstance(path) }
