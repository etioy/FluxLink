package core

import (
	"net"
	"sync/atomic"
	"time"

	"github.com/StrStark/advance-download-manager/internal/links"
)

var nextStreamID atomic.Uint64

type requestProgress struct {
	atomic.Int64                                   // last successful file write, in Unix milliseconds
	id                                             uint64
	received, written, reads, readTime, rangeBytes atomic.Int64
	peer                                           atomic.Pointer[ResponsePeer]
	socket                                         atomic.Pointer[links.SocketStats]
	conn                                           net.Conn
	socketSample                                   time.Time
}

func (p *requestProgress) sampleSocket() {
	if p.conn != nil && time.Since(p.socketSample) >= 5*time.Second {
		p.socketSample = time.Now()
		if stats, ok := links.ReadSocketStats(p.conn); ok {
			p.socket.Store(&stats)
		}
	}
}

type routeTiming struct {
	requests, connections, retries, failures, throttled atomic.Int64
	connection, headers, read, write, rateLimited       atomic.Int64
	received, written, permitDenied, permitWaiting      atomic.Int64
	permitWait, allocation, lockWait, retryDelay        atomic.Int64
	dns, tcp, tls, firstByte, stalls                    atomic.Int64
	reused, reads                                       atomic.Int64
}

func (s *routeTiming) snapshot() PathTiming {
	ms := func(v *atomic.Int64) float64 { return float64(v.Load()) / float64(time.Millisecond) }
	return PathTiming{
		Requests: s.requests.Load(), Connections: s.connections.Load(),
		ConnectionMS: ms(&s.connection), HeadersMS: ms(&s.headers),
		ReadMS: ms(&s.read), WriteMS: ms(&s.write), RateLimitedMS: ms(&s.rateLimited),
		Retries: s.retries.Load(), Failures: s.failures.Load(), Throttled: s.throttled.Load(),
		PayloadReceived: s.received.Load(), PayloadWritten: s.written.Load(),
		PermitDenied: s.permitDenied.Load(), PermitWaiting: s.permitWaiting.Load(),
		PermitWaitMS: ms(&s.permitWait), AllocationMS: ms(&s.allocation), LockWaitMS: ms(&s.lockWait),
		RetryDelayMS: ms(&s.retryDelay), DNSMS: ms(&s.dns), TCPMS: ms(&s.tcp),
		TLSMS: ms(&s.tls), FirstByteMS: ms(&s.firstByte), Stalls: s.stalls.Load(),
		Reused: s.reused.Load(), ReadCalls: s.reads.Load(),
	}
}
