//go:build !android || !cgo

package core

import "os"

const noFollowFlag = 0

func moveCompleted(root *os.Root, from, to string) error {
	return linkCompleted(root, from, to)
}
