//go:build android && cgo

package links

/*
#include <sys/socket.h>
#include <netinet/in.h>
#include <linux/tcp.h>

static int flux_tcp_info(int fd, struct tcp_info *info, int *rcvbuf) {
	socklen_t len = sizeof(*info);
	if (getsockopt(fd, IPPROTO_TCP, TCP_INFO, info, &len) != 0) return -1;
	len = sizeof(*rcvbuf);
	return getsockopt(fd, SOL_SOCKET, SO_RCVBUF, rcvbuf, &len);
}
*/
import "C"

import (
	"net"
	"syscall"
)

func ReadSocketStats(conn net.Conn) (SocketStats, bool) {
	if wrapped, ok := conn.(interface{ NetConn() net.Conn }); ok {
		conn = wrapped.NetConn()
	}
	socket, ok := conn.(syscall.Conn)
	if !ok {
		return SocketStats{}, false
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return SocketStats{}, false
	}
	var info C.struct_tcp_info
	var receiveBuffer C.int
	err = raw.Control(func(fd uintptr) {
		ok = C.flux_tcp_info(C.int(fd), &info, &receiveBuffer) == 0
	})
	if err != nil || !ok {
		return SocketStats{}, false
	}
	return SocketStats{
		RTTMicros:               uint32(info.tcpi_rtt),
		ReceiveSpace:            uint32(info.tcpi_rcv_space),
		ReceiveBuffer:           int(receiveBuffer),
		OutboundRetransmissions: uint32(info.tcpi_total_retrans),
	}, true
}
