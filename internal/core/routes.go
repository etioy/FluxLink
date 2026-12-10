package core

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Route is one network link for a download. Several routes let a download
// spread its connections across available links.
type Route struct {
	ID         string // stable key (the link ID, or "default")
	Generation int64
	Label      string // e.g. "Wi-Fi (wlan0)"
	Kind       string // link kind, for icons: ethernet | wifi | cellular | usb | vpn | other
	Client     *http.Client
	// Close invalidates idle connections when the underlying network disappears.
	Close func()
}

// Router picks the available network routes for a download URL.
type Router interface {
	Routes(rawURL string) ([]Route, error)
}

var ErrNoRoute = errors.New("no authorized network route is available")

// SetRouter installs the network router. Without one every
// download uses a single direct route.
func (m *Manager) SetRouter(r Router) {
	m.mu.Lock()
	m.router = r
	m.mu.Unlock()
}

func (m *Manager) routesFor(job *Job) ([]Route, error) {
	m.mu.Lock()
	r := m.router
	m.mu.Unlock()
	if r == nil {
		return []Route{{ID: "default", Client: m.client}}, nil
	}
	rs, err := r.Routes(job.URL)
	if err != nil {
		return nil, err
	}
	if len(rs) == 0 {
		return nil, ErrNoRoute
	}
	return rs, nil
}

// routeState tracks one route while a download runs.
type routeState struct {
	Route
	rangeURL      atomic.Pointer[string]
	bytes         atomic.Int64
	conns         atomic.Int32
	dead          atomic.Bool
	yield         atomic.Bool
	retryAt       time.Time
	recoveries    int
	rangeRejected bool
	requestMu     sync.Mutex
	requests      map[*requestProgress]struct{}
	timeStats     routeTiming
	lastResponse  atomic.Pointer[ResponsePeer]
	ctx           context.Context
	cancel        context.CancelFunc

	// speed sampling (guarded by routeSet.mu)
	sample speedState
}

// routeSet is the runner's view of its routes.
type routeSet struct {
	mu   sync.Mutex
	ctx  context.Context
	list []*routeState
}

func newRouteSet(ctx context.Context, rs []Route) *routeSet {
	s := &routeSet{ctx: ctx}
	for _, r := range rs {
		s.list = append(s.list, s.newRoute(r))
	}
	return s
}

func (s *routeSet) newRoute(r Route) *routeState {
	ctx, cancel := context.WithCancel(s.ctx)
	return &routeState{Route: r, ctx: ctx, cancel: cancel, sample: speedState{at: time.Now()}}
}

func (s *routeSet) all() []*routeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*routeState(nil), s.list...)
}

// alive returns routes that haven't been dropped.
func (s *routeSet) alive() []*routeState {
	var out []*routeState
	for _, r := range s.all() {
		if !r.dead.Load() {
			out = append(out, r)
		}
	}
	return out
}

// pick assigns new work to live routes using their measured rates.
func (s *routeSet) pick(limit int) *routeState {
	return s.pickExcluding(limit, "")
}

func (s *routeSet) pickExcluding(limit int, excludedKind string) *routeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *routeState
	bestScore := -1.0
	// Give every permitted route a small floor of work before using measured
	// speed to weight the remaining workers. A route that starts slowly (most
	// notably cellular) must not be permanently starved by the first samples.
	minimum := min(2, max(1, limit))
	var least *routeState
	for _, r := range s.list {
		if r.dead.Load() || r.conns.Load() >= int32(limit) || (excludedKind != "" && r.Kind == excludedKind) {
			continue
		}
		conns := float64(r.conns.Load())
		if least == nil || r.conns.Load() < least.conns.Load() {
			least = r
		}
		if r.conns.Load() < int32(minimum) {
			continue
		}
		score := r.sample.speed / (conns + 1)
		if r.sample.speed == 0 {
			score = -conns
		}
		if best == nil || score > bestScore {
			best, bestScore = r, score
		}
	}
	if least != nil && least.conns.Load() < int32(minimum) {
		return least
	}
	if best != nil {
		return best
	}
	return nil
}

// Allow a newly eligible route to join a saturated download promptly.
func (s *routeSet) offerSlot(target *routeState, limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	workers := target.conns.Load()
	if target.dead.Load() || workers >= int32(min(2, limit)) {
		return false
	}
	for _, donor := range s.list {
		if donor != target && !donor.dead.Load() && donor.conns.Load() >= workers+2 {
			return donor.yield.CompareAndSwap(false, true)
		}
	}
	return false
}

func (s *routeSet) reconcile(rs []Route) {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.list
	s.list = nil
	for _, r := range rs {
		var match *routeState
		for _, existing := range previous {
			if existing.ID == r.ID && existing.Client == r.Client {
				match = existing
				if existing.dead.Load() && !existing.rangeRejected && existing.recoveries < 4 && s.ctx.Err() == nil && !time.Now().Before(existing.retryAt) && existing.conns.Load() == 0 {
					match = s.newRoute(r)
					match.recoveries = existing.recoveries + 1
					match.bytes.Store(existing.bytes.Load())
					match.sample.last = match.bytes.Load()
				}
				break
			}
		}
		if match == nil {
			match = s.newRoute(r)
			log.Printf("Download route ready: %s", r.Kind)
		}
		s.list = append(s.list, match)
	}
	for _, old := range previous {
		keep := false
		for _, current := range s.list {
			if old == current {
				keep = true
				break
			}
		}
		if !keep {
			old.dead.Store(true)
			old.cancel()
			if old.Close != nil {
				old.Close()
			}
			log.Printf("Download route withdrawn: %s", old.Kind)
		}
	}
}

// drop marks rt as unusable for this download if at least one other route is
// still alive. It returns false when rt is the last one (the caller then
// fails the download with the error, as before).
func (s *routeSet) drop(rt *routeState) bool {
	return s.dropRoute(rt, false)
}

func (s *routeSet) dropRoute(rt *routeState, rejectRanges bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	rt.rangeRejected = rt.rangeRejected || rejectRanges
	if !rt.dead.Load() {
		rt.dead.Store(true)
		rt.retryAt = time.Now().Add(time.Second << min(rt.recoveries, 3))
		rt.cancel()
		if rt.Close != nil {
			rt.Close()
		}
	}
	for _, r := range s.list {
		if r != rt && !r.dead.Load() {
			return true
		}
	}
	return false
}

// tailShare estimates the fraction an idle worker can finish alongside the
// existing owner. Use an equal split until both routes have measurements.
func (s *routeSet) tailShare(owner string, target *routeState) float64 {
	if target == nil || owner == "" || owner == target.ID {
		return 0.5
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, donor := range s.list {
		if donor.ID == owner && donor.sample.speed > 0 && target.sample.speed > 0 {
			a := donor.sample.speed / float64(max(1, donor.conns.Load()))
			b := target.sample.speed / float64(max(1, target.conns.Load()))
			return b / (a + b)
		}
	}
	return 0.5
}

func (s *routeSet) multi() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.list) > 1 || (len(s.list) == 1 && s.list[0].Label != "")
}

// stats samples per-route speed for progress events.
func (s *routeSet) stats(now time.Time, active bool) []PathStat {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PathStat, 0, len(s.list))
	for _, r := range s.list {
		sp := r.sample.update(now, r.bytes.Load(), active && !r.dead.Load() && r.conns.Load() > 0)
		r.requestMu.Lock()
		established, active := 0, 0
		var streams []StreamSample
		for request := range r.requests {
			established++
			if stamp := request.Load(); stamp > 0 && now.UnixMilli()-stamp < 1000 {
				active++
			}
			if request.id != 0 {
				streams = append(streams, StreamSample{
					ID: request.id, Received: request.received.Load(), Written: request.written.Load(),
					ReadCalls: request.reads.Load(), ReadMS: float64(request.readTime.Load()) / float64(time.Millisecond),
					RangeBytes: request.rangeBytes.Load(), Response: request.peer.Load(), TCP: request.socket.Load(),
				})
			}
		}
		r.requestMu.Unlock()
		out = append(out, PathStat{ID: r.ID, Generation: r.Generation, Label: r.Label, Kind: r.Kind, Speed: sp, Conns: active, Workers: int(r.conns.Load()), Established: established, Bytes: r.bytes.Load(), Timing: r.timeStats.snapshot(), LastResponse: r.lastResponse.Load(), Streams: streams})
	}
	return out
}

func (s *routeSet) resetSample(r *routeState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.sample = speedState{last: r.bytes.Load(), at: time.Now()}
}

// probeAny prefers a confirmed ranged route, allowing a short grace period
// when a different network returns a streaming-only result first.
func (r *runner) probeAny(job *Job) (ProbeResult, *routeState, error) {
	all := r.routes.alive()
	if len(all) == 0 {
		return ProbeResult{}, nil, ErrNoRoute
	}
	type result struct {
		rt  *routeState
		pr  ProbeResult
		err error
	}
	ch := make(chan result, len(all))
	probes, stopProbes := context.WithCancel(r.ctx)
	defer stopProbes()
	for _, rt := range all {
		go func() {
			ctx, cancel := context.WithCancel(rt.ctx)
			defer cancel()
			stop := context.AfterFunc(probes, cancel)
			defer stop()
			host := jobHost(job.URL)
			if !r.m.acquireConnection(ctx, host, rt.Kind) {
				ch <- result{rt: rt, err: ctx.Err()}
				return
			}
			deadline, stopDeadline := context.WithTimeout(ctx, 20*time.Second)
			pr, err := Probe(deadline, rt.Client, job.URL, job.Headers)
			stopDeadline()
			r.m.releaseConnection(host, rt.Kind)
			ch <- result{rt, pr, err}
		}()
	}
	var firstErr error
	var streaming *result
	var timer *time.Timer
	var grace <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for pending := len(all); pending > 0; {
		var x result
		select {
		case x = <-ch:
			pending--
		case <-grace:
			return streaming.pr, streaming.rt, nil
		case <-r.ctx.Done():
			return ProbeResult{}, nil, r.ctx.Err()
		}
		if x.err == nil {
			if x.pr.Resumable && x.pr.Size > 0 {
				return x.pr, x.rt, nil
			}
			if streaming == nil {
				streaming = &x
				if pending > 0 {
					timer = time.NewTimer(750 * time.Millisecond)
					grace = timer.C
				}
			}
			continue
		}
		if firstErr == nil {
			firstErr = x.err
		}
		if len(all) > 1 && x.rt.ctx.Err() == nil {
			r.routes.drop(x.rt)
		}
	}
	if streaming != nil {
		return streaming.pr, streaming.rt, nil
	}
	return ProbeResult{}, nil, firstErr
}
