//go:build !linux

package webui

import (
	"os"
	"time"
)

type alongPage struct{}

func openAlongPage(string, int) *alongPage                           { return nil }
func (*alongPage) close()                                            {}
func (*alongPage) still(string) bool                                 { return false }
func (*alongPage) known() bool                                       { return false }
func (*alongPage) beat()                                             {}
func (*alongPage) take(os.FileInfo, string, int64, int64, int64) int { return -1 }
func (*alongPage) grown(int, int64)                                  {}
func (*alongPage) end(int, bool)                                     {}
func (*alongPage) waits(int) bool                                    { return false }
func (*alongPage) releaseBroken(int)                                 {}
func (*alongPage) free(int)                                          {}
func reserveFile(f *os.File, size int64) error                       { return f.Truncate(size) }
func fileNumber(os.FileInfo) (dev, ino uint64, ok bool)              { return 0, 0, false }
func (*alongPage) left() ([]int, []string)                           { return nil, nil }
func keepFileTime(*os.File, time.Time)                               {}
