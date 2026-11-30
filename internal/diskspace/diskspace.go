package diskspace

import (
	"os"
	"path/filepath"
)

// Free reports free bytes on the filesystem holding dir, walking up to the
// nearest existing ancestor.
func Free(dir string) (uint64, error) {
	d := dir
	for {
		if _, err := os.Stat(d); err == nil {
			return diskFree(d)
		}
		parent := filepath.Dir(d)
		if parent == d {
			return diskFree(d)
		}
		d = parent
	}
}
