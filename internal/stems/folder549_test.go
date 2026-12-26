package stems

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The lookups in the folder's own order ask for every file once, whatever is there.
func TestLookUpInPlaceAsksForEveryFile(t *testing.T) {
	root := t.TempDir()
	var paths []string
	for d, n := range map[string]int{"big": 40, "small": 3, "gone": 0} {
		dir := filepath.Join(root, d)
		if d != "gone" {
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for i := range n {
			p := filepath.Join(dir, fmt.Sprintf("%02d.mp3", i))
			if i%7 != 0 { // some are missing
				if err := os.WriteFile(p, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			paths = append(paths, p)
		}
		paths = append(paths, filepath.Join(dir, "not there.mp3"))
	}
	n := 0
	LookUpInPlace(paths, func() { n++ })
	if n != len(paths) {
		t.Fatalf("%d of %d files", n, len(paths))
	}
	LookUpInPlace(nil, nil)
}
