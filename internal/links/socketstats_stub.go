//go:build !android || !cgo

package links

import "net"

func ReadSocketStats(net.Conn) (SocketStats, bool) { return SocketStats{}, false }
