package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// A segment is only split when both halves would be at least this big.
	minSplit           = 1 << 20
	minRouteTail       = 256 << 10
	chunkSize          = 64 << 10
	readIdleTimeout    = 45 * time.Second
	maxJobWorkers      = 32
	dualNetworkWorkers = 2 * maxJobWorkers
)

var errRangeIgnored = errors.New("server ignored range request")
var errUnexpectedStream = errors.New("server returned an unexpected file response")
var errReadIdle = errors.New("download read idle timeout")

// runner drives one job from probe to completion. The manager owns the Job
// struct; the runner owns the live segment list while it runs and publishes
// it back through Manager.syncRunner.
type runner struct {
	stagedName  string
	stagedInfo  os.FileInfo
	probedRoute *routeState
	m           *Manager
	id          string
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}

	mu    sync.Mutex
	segs  []*Segment
	owned map[*Segment]bool

	downloaded atomic.Int64
	conns      atomic.Int32
	firstErr   error
	errOnce    sync.Once

	routes      *routeSet
	fixedRoutes bool // diagnostic snapshot; policy changes cancel the surrounding comparison
	routeMu     sync.Mutex
	routesPtr   atomic.Pointer[routeSet] // for the progress ticker
	wg          sync.WaitGroup
}

func newRunner(m *Manager, job *Job) *runner {
	ctx, cancel := context.WithCancel(context.Background())
	r := &runner{m: m, id: job.ID, ctx: ctx, cancel: cancel, done: make(chan struct{}), owned: map[*Segment]bool{}}
	r.downloaded.Store(job.Downloaded)
	for _, segment := range job.Segments {
		s := segment
		r.segs = append(r.segs, &s)
	}
	return r
}

// segments returns a copy of the live segment list.
func (r *runner) segments() []Segment {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Segment, len(r.segs))
	for i, s := range r.segs {
		out[i] = *s
	}
	return out
}

func (r *runner) ownedRanges() map[string]RangeOwnership {
	r.mu.Lock()
	defer r.mu.Unlock()
	byRoute := make(map[string]RangeOwnership)
	for s := range r.owned {
		if remaining := s.Remaining(); remaining > 0 {
			owned := byRoute[s.Path]
			owned.Ranges++
			owned.RemainingBytes += remaining
			byRoute[s.Path] = owned
		}
	}
	return byRoute
}

func (r *runner) run() {
	defer close(r.done)
	defer r.cancel()
	err := r.download()
	r.m.finishRunner(r, err)
}

func (r *runner) download() error {
	job := r.m.jobCopy(r.id)
	if job == nil {
		return errors.New("job vanished")
	}
	if err := validateDownloadURL(job.URL, job.Headers, job.AllowHTTP || r.m.privateRoot == ""); err != nil {
		return err
	}

	// A job that ran before owns its name and .part file; only a brand-new job
	// needs to dodge existing files.
	ranBefore := job.Probed
	routes, err := r.m.routesFor(job)
	for errors.Is(err, ErrNoRoute) && sleepCtx(r.ctx, 500*time.Millisecond) {
		routes, err = r.m.routesFor(job)
	}
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	if err != nil {
		return err
	}
	r.routes = newRouteSet(r.ctx, routes)
	r.routesPtr.Store(r.routes)
	stopWatching := make(chan struct{})
	defer close(stopWatching)
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopWatching:
				return
			case <-r.ctx.Done():
				return
			case <-ticker.C:
				r.refreshRoutes(job)
			}
		}
	}()

	// Probe (always on start: also validates that a resume is still safe).
	pr, probedRoute, err := r.probeAny(job)
	for r.ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, ErrNoRoute)) {
		if !sleepCtx(r.ctx, 250*time.Millisecond) {
			return r.ctx.Err()
		}
		pr, probedRoute, err = r.probeAny(job)
	}
	if err != nil {
		return err
	}
	r.probedRoute = probedRoute
	cacheRouteRangeURL(probedRoute, job.URL, pr.FinalURL)
	fresh := len(job.Segments) == 0 && job.Downloaded == 0
	if !fresh && (pr.Size != job.Size || !pr.Resumable || (job.ETag != "" && pr.ETag != "" && pr.ETag != job.ETag)) {
		// The remote file changed or can no longer be resumed: start over.
		job.Segments = nil
		job.Downloaded = 0
		fresh = true
	}
	if fresh && !job.Probed {
		// Keep a user-chosen filename; otherwise use what the server says.
		if job.Filename == "" {
			job.Filename = pr.Filename
		}
		job.Category = CategoryFor(job.Filename)
	}
	job.FinalURL, job.Size, job.Resumable = pr.FinalURL, pr.Size, pr.Resumable
	job.ETag, job.LastModified, job.ContentType = pr.ETag, pr.LastModified, pr.ContentType
	job.Probed = true

	root, err := r.m.openJobRoot(job, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if fresh && !ranBefore {
		job.Filename = uniqueName(job.Dir, job.Filename)
	}
	f, err := openPartial(root, job, fresh, !ranBefore)
	if err != nil {
		return err
	}
	defer f.Close()
	r.stagedName = job.Filename
	r.m.applyProbe(r.id, job, fresh)

	if job.Resumable && job.Size > 0 && !job.SingleConn {
		err = r.segmented(f, job, fresh)
	} else {
		err = r.stream(f, job)
	}
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	r.stagedInfo, err = f.Stat()
	return err
}

// segmented downloads with multiple connections and work stealing.
func (r *runner) segmented(f *os.File, job *Job, fresh bool) error {
	if fresh {
		if err := f.Truncate(job.Size); err != nil {
			return err
		}
		// Connections is per network. Give the initial workers distinct
		// ranges before any HTTP requests are issued.
		settings := r.m.settingsCopy()
		initial := min(jobWorkerLimit(settings), max(job.Connections, 1)*max(1, len(r.routes.alive())))
		if settings.PerHostLimit > 0 {
			initial = min(initial, settings.PerHostLimit)
		}
		if settings.GlobalConnectionLimit > 0 {
			initial = min(initial, settings.GlobalConnectionLimit)
		}
		job.Segments = splitInitial(job.Size, initial)
	}
	r.mu.Lock()
	r.segs = r.segs[:0]
	var done int64
	for i := range job.Segments {
		s := job.Segments[i]
		r.segs = append(r.segs, &s)
		done += s.Done
	}
	r.mu.Unlock()
	r.downloaded.Store(done)

	// Reallocate released segments and fill newly available route slots.
	host := jobHost(job.URL)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	completed := make(chan struct{}, dualNetworkWorkers)
	balance := routeBalance{direction: -1}
	limit := max(job.Connections, 1)
	var nextJoin time.Time
	var waitingRoute *routeState
	var waitingSince time.Time
	endWait := func() {
		if waitingRoute != nil {
			waitingRoute.timeStats.permitWait.Add(int64(time.Since(waitingSince)))
			waitingRoute.timeStats.permitWaiting.Add(-1)
			waitingRoute = nil
		}
	}
	defer endWait()
	independent := false
	for r.ctx.Err() == nil {
		settings := r.m.settingsCopy()
		workerLimit := jobWorkerLimit(settings)
		if settings.independentNetworkBudgets() && !independent {
			for _, rt := range r.routes.all() {
				rt.yield.Store(false)
			}
			balance = routeBalance{direction: -1}
		}
		independent = settings.independentNetworkBudgets()
		saturated := false
		for r.ctx.Err() == nil {
			rt := balance.preferred()
			if rt == nil && !balance.holdsWorkerCount() {
				rt = r.routes.pick(limit)
			}
			if rt == nil {
				endWait()
				break
			}
			atWorkerLimit := r.conns.Load() >= int32(workerLimit)
			reserved := !atWorkerLimit && r.m.tryConnection(host, rt.Kind)
			if !reserved && !atWorkerLimit && independent {
				// A full network budget must not prevent the other network
				// from using its available permits.
				if other := r.routes.pickExcluding(limit, rt.Kind); other != nil && r.m.tryConnection(host, other.Kind) {
					rt, reserved = other, true
				}
			}
			if !reserved {
				if !atWorkerLimit && r.m.diagnostics.Load() {
					rt.timeStats.permitDenied.Add(1)
					if waitingRoute != rt {
						endWait()
						waitingRoute, waitingSince = rt, time.Now()
						rt.timeStats.permitWaiting.Add(1)
					}
				} else {
					endWait()
				}
				saturated = true
				if !independent && balance.trial == nil && time.Now().After(nextJoin) && r.routes.offerSlot(rt, limit) {
					nextJoin = time.Now().Add(balanceMoveWait)
				}
				break
			}
			endWait()
			var allocating time.Time
			if r.m.diagnostics.Load() {
				allocating = time.Now()
			}
			seg := r.take(rt)
			if !allocating.IsZero() {
				rt.timeStats.allocation.Add(int64(time.Since(allocating)))
			}
			if seg == nil {
				r.m.releaseConnection(host, rt.Kind)
				break
			}
			r.startWorker(f, job, seg, rt, host, completed)
		}
		written := r.downloaded.Load()
		if !independent {
			balance.observe(time.Now(), r.routes.alive(), limit, saturated, written, job.Size-written)
		}
		if r.conns.Load() == 0 {
			done := true
			for _, s := range r.segments() {
				if s.Remaining() > 0 {
					done = false
					break
				}
			}
			if done {
				r.wg.Wait()
				return nil
			}
		}
		select {
		case <-r.ctx.Done():
		case <-completed:
		case <-tick.C:
		}
	}
	r.wg.Wait()
	if r.firstErr != nil {
		return r.firstErr
	}
	return r.ctx.Err()
}

func jobWorkerLimit(settings Settings) int {
	if settings.independentNetworkBudgets() {
		return dualNetworkWorkers
	}
	return maxJobWorkers
}

func splitInitial(size int64, conns int) []Segment {
	n := int64(max(conns, 1))
	if limit := size / minSplit; n > limit {
		n = limit
	}
	if n < 1 {
		n = 1
	}
	part := size / n
	segs := make([]Segment, 0, n)
	for i := int64(0); i < n; i++ {
		start := i * part
		end := start + part - 1
		if i == n-1 {
			end = size - 1
		}
		segs = append(segs, Segment{Start: start, End: end})
	}
	return segs
}

// A route cancellation releases the unfinished segment for reassignment.
func (r *runner) startWorker(f *os.File, job *Job, seg *Segment, rt *routeState, host string, completed chan<- struct{}) {
	r.conns.Add(1)
	rt.conns.Add(1)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		err := r.fetchRange(f, job, seg, rt, host)
		r.release(seg)
		if err != nil && r.ctx.Err() == nil && rt.ctx.Err() == nil {
			if errors.Is(err, errRangeIgnored) {
				if !r.routes.dropRoute(rt, true) {
					r.fail(err)
				}
			} else {
				r.refreshRoutes(job)
				if rt.ctx.Err() == nil && !r.routes.drop(rt) {
					r.fail(err)
				}
			}
		}
		rt.conns.Add(-1)
		r.conns.Add(-1)
		select {
		case completed <- struct{}{}:
		default:
		}
	}()
}

func (r *runner) refreshRoutes(job *Job) {
	if r.fixedRoutes {
		return
	}
	r.routeMu.Lock()
	defer r.routeMu.Unlock()
	routes, err := r.m.routesFor(job)
	if err == nil || errors.Is(err, ErrNoRoute) {
		r.routes.reconcile(routes)
	}
}

// take returns an unowned incomplete segment, or splits the largest active
// one in half and returns the new tail. nil means there is nothing left.
func (r *runner) take(rt *routeState) *Segment {
	r.mu.Lock()
	defer r.mu.Unlock()
	path := ""
	if rt != nil && r.routes != nil && r.routes.multi() {
		path = rt.ID
	}
	for _, s := range r.segs {
		if !r.owned[s] && s.Remaining() > 0 {
			r.owned[s] = true
			s.Path = path
			return s
		}
	}
	var best *Segment
	for _, s := range r.segs {
		if r.owned[s] && (best == nil || s.Remaining() > best.Remaining()) {
			best = s
		}
	}
	minTail := int64(minSplit)
	if rt != nil && rt.Label != "" {
		// A fast route can finish a useful tail before the slow route drains
		// its remaining range. Keep initial splits larger to limit requests.
		minTail = minRouteTail
	}
	// A worker can be writing its next chunk outside the segment lock.
	// Keep the split beyond that chunk even before its cursor is committed.
	minTail = max(minTail, int64(chunkSize))
	if best == nil || best.Remaining() < 2*minTail {
		return nil
	}
	pos := best.Start + best.Done
	remaining := best.Remaining()
	tailBytes := remaining / 2
	if r.routes != nil && best.Path != path {
		tailBytes = int64(float64(remaining) * r.routes.tailShare(best.Path, rt))
	}
	// A newly recovered route's first samples can underestimate its capacity.
	// Keep the measured split within usable bounds instead of denying the
	// worker a range when both sides can safely receive one.
	tailBytes = min(max(tailBytes, minTail), remaining-minTail)
	mid := pos + remaining - tailBytes
	tail := &Segment{Start: mid, End: best.End, Path: path}
	best.End = mid - 1
	r.segs = append(r.segs, tail)
	r.owned[tail] = true
	return tail
}

func (r *runner) release(s *Segment) {
	r.mu.Lock()
	delete(r.owned, s)
	r.mu.Unlock()
}

func (r *runner) fail(err error) {
	r.errOnce.Do(func() {
		r.firstErr = err
		r.cancel()
	})
}

// fetchRange downloads the remaining bytes of seg, retrying transient errors.
func (r *runner) fetchRange(f *os.File, job *Job, seg *Segment, rt *routeState, host string) error {
	maxRetries := r.m.settingsCopy().MaxRetries
	for attempt := 0; ; attempt++ {
		if attempt > 0 && !r.acquireRoutePermit(rt, host) {
			return rt.ctx.Err()
		}
		r.mu.Lock()
		from, end := seg.Start+seg.Done, seg.End
		r.mu.Unlock()
		if from > end {
			r.m.releaseConnection(host, rt.Kind)
			return nil
		}
		err := r.fetchOnce(f, job, seg, rt, from, end)
		if err != nil {
			r.m.noteServerThrottle(host, err)
		}
		r.m.releaseConnection(host, rt.Kind)
		if err == nil {
			return nil
		}
		if rt.ctx.Err() != nil {
			return rt.ctx.Err()
		}
		if errors.Is(err, errRangeIgnored) || attempt >= maxRetries || !retryable(err) {
			return err
		}
		rt.timeStats.retries.Add(1)
		if !r.waitRetry(rt, backoff(attempt, err)) {
			return rt.ctx.Err()
		}
	}
}

func (r *runner) acquireRoutePermit(rt *routeState, host string) bool {
	if !r.m.diagnostics.Load() {
		return r.m.acquireConnection(rt.ctx, host, rt.Kind)
	}
	start := time.Now()
	rt.timeStats.permitWaiting.Add(1)
	ok := r.m.acquireConnection(rt.ctx, host, rt.Kind)
	rt.timeStats.permitWaiting.Add(-1)
	rt.timeStats.permitWait.Add(int64(time.Since(start)))
	return ok
}

func (r *runner) waitRetry(rt *routeState, delay time.Duration) bool {
	if !r.m.diagnostics.Load() {
		return sleepCtx(rt.ctx, delay)
	}
	start := time.Now()
	ok := sleepCtx(rt.ctx, delay)
	rt.timeStats.retryDelay.Add(int64(time.Since(start)))
	return ok
}

func (r *runner) fetchOnce(f *os.File, job *Job, seg *Segment, rt *routeState, from, end int64) error {
	if cached := rt.rangeURL.Load(); cached != nil {
		err := r.fetchRangeURL(f, job, seg, rt, *cached, from, end)
		stale := errors.Is(err, errRangeIgnored)
		var response *httpError
		if errors.As(err, &response) {
			switch response.code {
			case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
				stale = true
			}
		}
		if !stale {
			return err
		}
		// The CDN may have expired this URL. Resolve a fresh one over
		// the same network, with the same range and connection permit.
		rt.rangeURL.CompareAndSwap(cached, nil)
	}
	return r.fetchRangeURL(f, job, seg, rt, job.URL, from, end)
}

func (r *runner) fetchRangeURL(f *os.File, job *Job, seg *Segment, rt *routeState, rawURL string, from, end int64) error {
	ctx, cancel := context.WithCancel(rt.ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	applyHeadersForURL(req, job.Headers, job.URL)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, end))
	if job.ETag != "" {
		req.Header.Set("If-Range", job.ETag)
	}
	resp, last, finish, err := rt.request(req, r.m.diagnostics.Load())
	defer finish()
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkLanding(job.URL, resp); err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		// Servers may treat a range covering the entire file as an ordinary
		// GET. The body starts at zero, so it still fits this segment.
		if from != 0 || end != job.Size-1 ||
			(resp.ContentLength >= 0 && resp.ContentLength != job.Size) {
			return errRangeIgnored
		}
	case http.StatusPartialContent:
		contentRange := resp.Header.Get("Content-Range")
		if contentRangeStart(contentRange) != from || parseContentRangeTotal(contentRange) != job.Size {
			return errRangeIgnored
		}
	default:
		return &httpError{code: resp.StatusCode, status: resp.Status, retryAfter: resp.Header.Get("Retry-After")}
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return errRangeIgnored
	}
	if tag := resp.Header.Get("ETag"); job.ETag != "" && tag != "" && tag != job.ETag {
		return errRangeIgnored
	}
	if rawURL == job.URL && resp.Request != nil && resp.Request.URL != nil {
		cacheRouteRangeURL(rt, job.URL, resp.Request.URL.String())
	}
	if last.id != 0 {
		last.rangeBytes.Store(end - from + 1)
	}
	return r.copyInto(f, &idleReader{body: resp.Body, cancel: cancel, timeout: readIdleTimeout}, seg, rt, last, true)
}

func cacheRouteRangeURL(rt *routeState, original, effective string) {
	if rt == nil || effective == "" || effective == original {
		return
	}
	from, err := url.Parse(original)
	target, targetErr := url.Parse(effective)
	// Cache only a different HTTPS origin. Replaying same-origin redirects
	// must preserve the header policy for every hop, including out and back.
	if err == nil && targetErr == nil && target.Scheme == "https" && target.Host != "" &&
		target.User == nil && !sameOrigin(from, target) {
		rt.rangeURL.Store(&effective)
	}
}

// copyInto writes body at the segment's cursor until the segment's (possibly
// shrinking) end is reached.
func (r *runner) copyInto(f io.WriterAt, body io.Reader, seg *Segment, rt *routeState, last *requestProgress, segmented bool) error {
	buf := make([]byte, chunkSize)
	var reads, writes, limiter time.Duration
	diagnostics := last.id != 0
	var lockWait time.Duration
	flushTimings := func() {
		rt.timeStats.read.Add(int64(reads))
		rt.timeStats.write.Add(int64(writes))
		rt.timeStats.rateLimited.Add(int64(limiter))
		if diagnostics {
			rt.timeStats.lockWait.Add(int64(lockWait))
			lockWait = 0
		}
		reads, writes, limiter = 0, 0, 0
	}
	defer flushTimings()
	chunks := 0
	for {
		start := time.Now()
		n, rerr := body.Read(buf)
		readTime := time.Since(start)
		reads += readTime
		if diagnostics {
			rt.timeStats.received.Add(int64(n))
			rt.timeStats.reads.Add(1)
			last.received.Add(int64(n))
			last.reads.Add(1)
			last.readTime.Add(int64(readTime))
			last.sampleSocket()
		}
		chunks++
		if chunks%32 == 0 {
			flushTimings()
		}
		if n > 0 {
			start = time.Now()
			err := r.m.limiter.WaitN(rt.ctx, n)
			limiter += time.Since(start)
			if err != nil {
				return err
			}
			if diagnostics {
				start = time.Now()
			}
			r.mu.Lock()
			if diagnostics {
				lockWait += time.Since(start)
			}
			pos := seg.Start + seg.Done
			allowed := min(int64(n), seg.End-pos+1)
			r.mu.Unlock()
			if allowed <= 0 {
				return nil
			}
			start = time.Now()
			_, err = f.WriteAt(buf[:allowed], pos)
			writes += time.Since(start)
			if err != nil {
				r.fail(err)
				return err
			}
			if diagnostics {
				start = time.Now()
			}
			r.mu.Lock()
			if diagnostics {
				lockWait += time.Since(start)
			}
			seg.Done += allowed
			finished := seg.Remaining() <= 0
			r.mu.Unlock()
			r.downloaded.Add(allowed)
			rt.bytes.Add(allowed)
			r.m.transfers.record(rt.Kind, allowed)
			if diagnostics {
				rt.timeStats.written.Add(allowed)
				last.written.Add(allowed)
			}
			last.Store(time.Now().UnixMilli())
			if finished || (segmented && rt.yield.CompareAndSwap(true, false)) {
				return nil
			}
		}
		if rerr == io.EOF {
			r.mu.Lock()
			rem := seg.Remaining()
			r.mu.Unlock()
			if rem > 0 {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if rerr != nil {
			if diagnostics && errors.Is(rerr, errReadIdle) {
				rt.timeStats.stalls.Add(1)
			}
			return rerr
		}
	}
}

// stream downloads over a single connection for servers without range
// support or unknown sizes. It always restarts from zero.
func (r *runner) stream(f *os.File, job *Job) error {
	for {
		rt := r.probedRoute
		if rt == nil || rt.ctx.Err() != nil {
			rt = r.routes.pick(1)
		}
		if rt == nil {
			if !sleepCtx(r.ctx, 500*time.Millisecond) {
				return r.ctx.Err()
			}
			continue
		}
		err := r.streamOnRoute(f, job, rt)
		if err == nil || r.ctx.Err() != nil {
			return err
		}
		if rt.ctx.Err() == nil && (!retryable(err) || !r.routes.drop(rt)) {
			return err
		}
	}
}

func (r *runner) streamOnRoute(f *os.File, job *Job, rt *routeState) error {
	host := jobHost(job.URL)
	r.conns.Store(1)
	rt.conns.Store(1)
	defer func() {
		r.conns.Store(0)
		rt.conns.Store(0)
	}()
	maxRetries := r.m.settingsCopy().MaxRetries
	for attempt := 0; ; attempt++ {
		if !r.acquireRoutePermit(rt, host) {
			return rt.ctx.Err()
		}
		err := r.streamOnce(f, job, rt)
		r.m.releaseConnection(host, rt.Kind)
		if err == nil || rt.ctx.Err() != nil || attempt >= maxRetries || !retryable(err) {
			if r.ctx.Err() != nil {
				return r.ctx.Err()
			}
			return err
		}
		rt.timeStats.retries.Add(1)
		if !r.waitRetry(rt, backoff(attempt, err)) {
			return rt.ctx.Err()
		}
	}
}

func jobHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return raw
	}
	return strings.ToLower(u.Hostname())
}

func (r *runner) streamOnce(f *os.File, job *Job, rt *routeState) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	seg := &Segment{Start: 0, End: 1<<62 - 1}
	if job.Size > 0 {
		seg.End = job.Size - 1
	}
	r.mu.Lock()
	r.segs = []*Segment{seg}
	r.mu.Unlock()
	r.downloaded.Store(0)
	r.routes.resetSample(rt)

	ctx, cancel := context.WithCancel(rt.ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, job.URL, nil)
	if err != nil {
		return err
	}
	applyHeadersForURL(req, job.Headers, job.URL)
	resp, last, finish, err := rt.request(req, r.m.diagnostics.Load())
	defer finish()
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkLanding(job.URL, resp); err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &httpError{code: resp.StatusCode, status: resp.Status, retryAfter: resp.Header.Get("Retry-After")}
	}
	if resp.StatusCode == http.StatusPartialContent ||
		(job.Size > 0 && resp.ContentLength >= 0 && resp.ContentLength != job.Size) {
		return errUnexpectedStream
	}
	err = r.copyInto(f, &idleReader{body: resp.Body, cancel: cancel, timeout: readIdleTimeout}, seg, rt, last, false)
	if err == io.ErrUnexpectedEOF && job.Size <= 0 {
		err = nil // unknown length: EOF is the end
	}
	if err == nil && job.Size <= 0 {
		size := r.downloaded.Load()
		r.mu.Lock()
		seg.End = size - 1
		r.mu.Unlock()
		r.m.setSize(r.id, size)
	}
	return err
}

// Track only the interval in which this request owns a transport connection.
func (rt *routeState) request(req *http.Request, diagnostics bool) (*http.Response, *requestProgress, func(), error) {
	last := new(requestProgress)
	if diagnostics {
		last.id = nextStreamID.Add(1)
	}
	var waitingSince atomic.Int64
	var peer atomic.Pointer[net.TCPAddr]
	var socket atomic.Pointer[net.Conn]
	start := time.Now()
	trace := &httptrace.ClientTrace{GetConn: func(string) {
		waitingSince.Store(int64(time.Since(start)))
	}, GotConn: func(info httptrace.GotConnInfo) {
		address, _ := info.Conn.RemoteAddr().(*net.TCPAddr)
		peer.Store(address)
		if diagnostics {
			socket.Store(&info.Conn)
			if info.Reused {
				rt.timeStats.reused.Add(1)
			}
		}
		if elapsed := int64(time.Since(start)) - waitingSince.Load(); elapsed >= 0 {
			rt.timeStats.connection.Add(elapsed)
			rt.timeStats.connections.Add(1)
		}
		rt.requestMu.Lock()
		if rt.requests == nil {
			rt.requests = make(map[*requestProgress]struct{})
		}
		rt.requests[last] = struct{}{}
		rt.requestMu.Unlock()
	}}
	if diagnostics {
		var dns, connect, handshake atomic.Int64
		elapsed := func() int64 { return int64(time.Since(start)) + 1 }
		record := func(mark, counter *atomic.Int64) {
			if since := mark.Swap(0); since > 0 {
				counter.Add(elapsed() - since)
			}
		}
		trace.DNSStart = func(httptrace.DNSStartInfo) { dns.Store(elapsed()) }
		trace.DNSDone = func(httptrace.DNSDoneInfo) { record(&dns, &rt.timeStats.dns) }
		trace.ConnectStart = func(string, string) { connect.CompareAndSwap(0, elapsed()) }
		trace.ConnectDone = func(string, string, error) { record(&connect, &rt.timeStats.tcp) }
		trace.TLSHandshakeStart = func() { handshake.Store(elapsed()) }
		trace.TLSHandshakeDone = func(tls.ConnectionState, error) { record(&handshake, &rt.timeStats.tls) }
		trace.GotFirstResponseByte = func() { rt.timeStats.firstByte.Add(int64(time.Since(start))) }
	}
	resp, err := rt.Client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if resp != nil {
		address := "unknown"
		family := ""
		if tcp := peer.Load(); tcp != nil {
			address = "local"
			if tcp.IP.To4() != nil {
				family = "IPv4"
			} else if tcp.IP.To16() != nil {
				family = "IPv6"
			}
			if tcp.IP.IsGlobalUnicast() && !tcp.IP.IsPrivate() {
				address = tcp.IP.String()
			}
		}
		info := &ResponsePeer{Peer: address, Family: family, Protocol: fmt.Sprintf("HTTP/%d.%d", resp.ProtoMajor, resp.ProtoMinor), Status: resp.StatusCode}
		rt.lastResponse.Store(info)
		if diagnostics {
			last.peer.Store(info)
			if conn := socket.Load(); conn != nil {
				last.conn = *conn
				last.sampleSocket()
			}
		}
	}
	rt.timeStats.headers.Add(int64(time.Since(start)))
	rt.timeStats.requests.Add(1)
	if err != nil || (resp != nil && resp.StatusCode >= 400) {
		rt.timeStats.failures.Add(1)
	}
	if resp != nil && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) {
		rt.timeStats.throttled.Add(1)
	}
	return resp, last, func() {
		rt.requestMu.Lock()
		delete(rt.requests, last)
		rt.requestMu.Unlock()
	}, err
}

type httpError struct {
	code       int
	status     string
	retryAfter string
}

func (e *httpError) Error() string { return statusError(e.code) }

func retryable(err error) bool {
	var he *httpError
	if errors.As(err, &he) {
		return he.code == 408 || he.code == 425 || he.code == 429 || he.code >= 500
	}
	return !errors.Is(err, context.Canceled) && !errors.Is(err, errUnexpectedStream)
}

// idleReader cancels its HTTP request if a body read stops making progress.
// The timer only runs during Read, so writes and configured throttling do not
// count against the timeout.
type idleReader struct {
	body    io.Reader
	cancel  context.CancelFunc
	timeout time.Duration
	timer   *time.Timer
}

func (r *idleReader) Read(dst []byte) (int, error) {
	if r.timer == nil {
		r.timer = time.AfterFunc(r.timeout, r.cancel)
	} else {
		r.timer.Reset(r.timeout)
	}
	n, err := r.body.Read(dst)
	if !r.timer.Stop() {
		return n, fmt.Errorf("%w after %s", errReadIdle, r.timeout)
	}
	return n, err
}

func backoff(attempt int, err error) time.Duration {
	var he *httpError
	if errors.As(err, &he) && he.retryAfter != "" {
		if s, e := strconv.Atoi(he.retryAfter); e == nil && s > 0 && s < 300 {
			return time.Duration(s) * time.Second
		}
	}
	d := time.Duration(500<<min(attempt, 6)) * time.Millisecond // 0.5s .. 32s
	return d/2 + time.Duration(rand.Int64N(int64(d/2)+1))
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func contentRangeStart(v string) int64 {
	// bytes 100-199/1000
	v = strings.TrimPrefix(strings.TrimSpace(v), "bytes ")
	dash := strings.IndexByte(v, '-')
	if dash < 0 {
		return -1
	}
	n, err := strconv.ParseInt(v[:dash], 10, 64)
	if err != nil {
		return -1
	}
	return n
}

func joinPath(dir, name string) string { return filepath.Join(dir, name) }

// uniqueName returns name, or "name (n).ext" if it (or its .part) exists.
func uniqueName(dir, name string) string {
	exists := func(n string) bool {
		_, e1 := os.Lstat(filepath.Join(dir, n))
		_, e2 := os.Lstat(filepath.Join(dir, n+".part"))
		return e1 == nil || e2 == nil
	}
	if !exists(name) {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if strings.HasSuffix(strings.ToLower(base), ".tar") {
		ext = base[len(base)-4:] + ext
		base = base[:len(base)-4]
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if !exists(cand) {
			return cand
		}
	}
}
