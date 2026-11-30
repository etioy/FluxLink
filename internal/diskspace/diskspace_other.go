//go:build !linux && !android && !darwin && !freebsd && !openbsd && !netbsd && !windows

package diskspace

import "errors"

func diskFree(string) (uint64, error) {
	return 0, errors.New("disk space is not supported on this platform")
}
