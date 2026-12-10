//go:build android && cgo

package core

/*
#include <errno.h>
#include <stdlib.h>
#include <sys/syscall.h>
#include <unistd.h>

static int rename_without_replacing(int dir, const char *old, const char *next) {
	// RENAME_NOREPLACE is flag 1. Use the syscall for API 26 compatibility.
	return syscall(SYS_renameat2, dir, old, dir, next, 1) == 0 ? 0 : errno;
}
*/
import "C"

import (
	"os"
	"syscall"
	"unsafe"
)

const noFollowFlag = syscall.O_NOFOLLOW

func moveCompleted(root *os.Root, from, to string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	source, target := C.CString(from), C.CString(to)
	defer C.free(unsafe.Pointer(source))
	defer C.free(unsafe.Pointer(target))
	if errno := C.rename_without_replacing(C.int(dir.Fd()), source, target); errno != 0 {
		switch syscall.Errno(errno) {
		case syscall.ENOSYS, syscall.EINVAL, syscall.EOPNOTSUPP, syscall.EPERM:
			return linkCompleted(root, from, to)
		default:
			return &os.LinkError{Op: "finalize download", Old: from, New: to, Err: syscall.Errno(errno)}
		}
	}
	return nil
}
