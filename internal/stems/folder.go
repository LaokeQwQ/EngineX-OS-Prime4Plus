package stems

import (
	"io/fs"
	"os"
	"path/filepath"
)

// readDirInPlace reads a folder in the order its entries have on the drive. A FAT or exFAT folder is a
// list: to find a name the system walks it. exFAT goes on from the entry it found last, so that asking
// for the files in the folder's own order takes one walk for all of them, and in the order of their
// names (os.ReadDir) one for each. With 4,000 songs that is seconds, with 10,000 it was a minute (#549).
func readDirInPlace(dir string) ([]fs.DirEntry, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// LookUpInPlace asks for the files at paths once, folder by folder in each folder's own order, so
// that the system knows them when each is asked for by itself. It changes no answer, only how long the
// answers take. looked is told after each file; nil is fine.
func LookUpInPlace(paths []string, looked func()) {
	byDir := map[string]map[string]bool{}
	var dirs []string
	for _, p := range paths {
		d := filepath.Dir(p)
		if byDir[d] == nil {
			byDir[d] = map[string]bool{}
			dirs = append(dirs, d)
		}
		byDir[d][filepath.Base(p)] = true
	}
	for _, d := range dirs {
		want := byDir[d]
		if len(want) >= 8 { // for a few it is not worth to read the whole folder
			entries, _ := readDirInPlace(d)
			for _, e := range entries {
				if want[e.Name()] {
					_, _ = os.Lstat(filepath.Join(d, e.Name()))
					delete(want, e.Name())
					if looked != nil {
						looked()
					}
				}
			}
		}
		if looked != nil {
			for range want {
				looked()
			}
		}
	}
}
