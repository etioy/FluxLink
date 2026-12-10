package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	highComparisonStreams = maxJobWorkers
	highComparisonBlock   = highComparisonStreams * comparisonRange
	highComparisonWindow  = 10 * time.Second
	highComparisonWarmup  = time.Second
)

type HighComparisonPath struct {
	PeakEstablished int                  `json:"peakEstablished"`
	MinEstablished  int                  `json:"minEstablishedDuringWindow"`
	MinTransferring int                  `json:"minTransferringDuringWindow"`
	EndEstablished  int                  `json:"establishedAtEnd"`
	EndTransferring int                  `json:"transferringAtEnd"`
	WrittenBytes    int64                `json:"measuredWrittenBytes,omitempty"`
	BytesPerSecond  float64              `json:"bytesPerSecond,omitempty"`
	Endpoints       []ComparisonEndpoint `json:"endpoints"`
}

type ComparisonEndpoint struct {
	Host   string `json:"host"`
	Peer   string `json:"peer,omitempty"`
	Family string `json:"family,omitempty"`
	Proto  string `json:"protocol"`
	Status int    `json:"status"`
}

type highSource struct {
	url  string
	size int64
	etag string
}

func (m *Manager) compareHigh(ctx context.Context, routes [2]*Route, raw string, window time.Duration, publish func(ComparisonProgress)) PathComparison {
	report := PathComparison{StartedAt: time.Now().UTC(), Streams: highComparisonStreams, Phases: []ComparisonPhase{}}
	if retry := m.comparisonRetryAt(jobHost(raw)); !retry.IsZero() {
		report.Stopped = "The source is still in Retry-After cooldown."
		report.RetryAt = &retry
		return report
	}
	if publish != nil {
		publish(ComparisonProgress{Stage: "source", LimitSeconds: comparisonSetup.Seconds()})
	}
	source, err := m.checkHighSource(ctx, routes, raw)
	if err != nil {
		report.Stopped = err.Error()
		if ctx.Err() != nil {
			report.Stopped = "Comparison interrupted during the source check."
		}
		if retry := m.comparisonRetryAt(jobHost(raw)); !retry.IsZero() {
			report.RetryAt = &retry
		}
		return report
	}
	plan := []struct {
		name string
		mask [2]bool
		disk bool
	}{
		{"Wi-Fi only · transport", [2]bool{true, false}, false},
		{"Mobile only · transport", [2]bool{false, true}, false},
		{"Both · transport", [2]bool{true, true}, false},
		{"Both · download engine", [2]bool{true, true}, true},
	}
	for i, phase := range plan {
		if ctx.Err() != nil {
			report.Stopped = "Comparison interrupted."
			break
		}
		sample := m.compareHighPhase(ctx, phase.name, routes, phase.mask, source, phase.disk, window,
			comparisonPhaseProgress(publish, phase.name, i+1, len(plan)))
		report.Phases = append(report.Phases, sample)
		if sample.RetryAt != nil {
			report.Stopped = "Source throttled the comparison. Later phases were skipped."
			report.RetryAt = sample.RetryAt
			break
		}
	}
	report.EndpointNote = highEndpointNote(report.Phases)
	return report
}

func (m *Manager) checkHighSource(ctx context.Context, routes [2]*Route, raw string) (highSource, error) {
	ctx, cancel := context.WithTimeout(ctx, comparisonSetup)
	defer cancel()
	host := jobHost(raw)
	source := highSource{url: raw}
	for _, route := range routes {
		if !m.acquireConnection(ctx, host, route.Kind) {
			return source, errors.New("could not reserve source check on both networks")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, raw, nil)
		if err != nil {
			m.releaseConnection(host, route.Kind)
			return source, errors.New("invalid HTTPS source")
		}
		applyHeadersForURL(req, nil, raw)
		resp, err := m.highClient(route, nil, host, func(string) { cancel() }).Do(req)
		m.releaseConnection(host, route.Kind)
		if err != nil {
			if !m.comparisonRetryAt(host).IsZero() {
				return source, errors.New("source throttled the connection check")
			}
			return source, errors.New("HTTPS source check failed on an authorized network")
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength < 2*highComparisonBlock {
			return source, errors.New("source must return a size of at least 256 MiB on both networks")
		}
		tag := resp.Header.Get("ETag")
		if source.size != 0 && (source.size != resp.ContentLength || (tag != "" && source.etag != "" && tag != source.etag)) {
			return source, errors.New("the networks received different representations of the source")
		}
		source.size = resp.ContentLength
		if tag != "" {
			source.etag = tag
		}
	}
	return source, nil
}

func (m *Manager) compareHighPhase(parent context.Context, name string, routes [2]*Route, mask [2]bool, source highSource, disk bool, window time.Duration, publish func(ComparisonProgress)) ComparisonPhase {
	phase := ComparisonPhase{Name: name, Outcome: "inconclusive", Paths: []ComparisonPath{}}
	host := jobHost(source.url)
	if until := m.comparisonRetryAt(host); !until.IsZero() {
		phase.EndReason, phase.RetryAt = "skipped during provider cooldown", &until
		return phase
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(context.Canceled)
	stop := func(reason string) { cancel(errors.New(reason)) }
	publish(ComparisonProgress{Stage: "setup", LimitSeconds: comparisonSetup.Seconds()})
	var meters []*highMeter
	var bound []Route
	for i, use := range mask {
		if use {
			route := *routes[i]
			meter := newHighMeter(source, stop)
			route.Client = m.highClient(&route, meter, host, stop)
			bound, meters = append(bound, route), append(meters, meter)
			phase.Paths = append(phase.Paths, ComparisonPath{Network: route.Kind, Route: route.ID,
				Generation: route.Generation, Source: "A", Observed: &HighComparisonPath{}})
		}
	}
	// The engine phase uses the regular segmented runner and WriteAt path
	// with a bounded excerpt. It never registers a job or finalizes a file.
	var runner *runner
	var workers sync.WaitGroup
	if disk {
		scratch, err := os.CreateTemp(m.privateRoot, ".fluxlink-comparison-*")
		if err != nil {
			phase.EndReason = "could not create private staging file"
			return phase
		}
		if err := os.Remove(scratch.Name()); err != nil {
			defer os.Remove(scratch.Name())
		}
		defer scratch.Close()
		if err := scratch.Truncate(2 * highComparisonBlock); err != nil {
			phase.EndReason = "could not size private staging file"
			return phase
		}
		job := &Job{URL: source.url, Size: source.size, ETag: source.etag, Connections: highComparisonStreams,
			Segments: splitInitial(2*highComparisonBlock, 2*highComparisonStreams)}
		runner = newRunner(m, job)
		defer runner.cancel()
		runner.routes = newRouteSet(runner.ctx, bound)
		runner.fixedRoutes = true
		onCancel := context.AfterFunc(ctx, runner.cancel)
		defer onCancel()
		workers.Go(func() {
			_ = runner.segmented(scratch, job, false)
			stop("download engine ended before the window completed")
		})
		workers.Go(func() {
			// Match the manager's normal throughput sampling cadence while
			// the isolated runner has no public progress events.
			tick := time.NewTicker(400 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-tick.C:
					runner.routes.stats(now, true)
				}
			}
		})
	} else {
		for _, route := range bound {
			offset := int64(0)
			if route.Kind == "cellular" {
				offset = highComparisonBlock
			}
			for i := range highComparisonStreams {
				workers.Go(func() {
					m.highRawRead(ctx, route, source, offset+int64(i*comparisonRange), stop)
				})
			}
		}
	}

	m.measureHighPhase(ctx, &phase, meters, runner, window, publish)
	publish(ComparisonProgress{Stage: "finishing"})
	cancel(context.Canceled)
	workers.Wait()
	if runner != nil {
		for i, state := range runner.routes.all() {
			phase.Paths[i].Timing = state.timeStats.snapshot()
		}
	}
	for i, meter := range meters {
		phase.Paths[i].Bytes = meter.received.Load()
		phase.Paths[i].Observed.Endpoints = meter.endpointList()
	}
	if until := m.comparisonRetryAt(host); !until.IsZero() {
		phase.Outcome, phase.EndReason, phase.RetryAt = "inconclusive", "provider throttled the comparison", &until
	}
	return phase
}

func (m *Manager) highRawRead(ctx context.Context, route Route, source highSource, start int64, stop func(string)) {
	host := jobHost(source.url)
	if !m.acquireConnection(ctx, host, route.Kind) {
		return
	}
	defer m.releaseConnection(host, route.Kind)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.url, nil)
	if err != nil {
		stop("invalid diagnostic request")
		return
	}
	applyHeadersForURL(req, nil, source.url)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+comparisonRange-1))
	if source.etag != "" {
		req.Header.Set("If-Range", source.etag)
	}
	resp, err := route.Client.Do(req)
	if err != nil {
		stop("a bound transport request failed")
		return
	}
	defer resp.Body.Close()
	_, err = io.CopyN(io.Discard, resp.Body, comparisonRange)
	if err != nil {
		stop("a transport stream ended early")
	} else {
		stop("a stream reached its byte allowance before the sustained window ended")
	}
}

func (m *Manager) highClient(route *Route, meter *highMeter, sourceHost string, stop func(string)) *http.Client {
	client := *route.Client
	if client.CheckRedirect == nil {
		client.CheckRedirect = SafeRedirect
	}
	base := client.Transport
	client.Transport = comparisonRoundTripper(func(req *http.Request) (*http.Response, error) {
		if base == nil || !m.comparisonRetryAt(req.URL.Hostname()).IsZero() || !m.comparisonRetryAt(sourceHost).IsZero() {
			return nil, errComparisonCooldown
		}
		var peer atomic.Pointer[net.TCPAddr]
		trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
			if addr, ok := info.Conn.RemoteAddr().(*net.TCPAddr); ok {
				peer.Store(addr)
			}
		}}
		resp, err := base.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
		if err != nil {
			stop("a bound transport request failed")
			return nil, err
		}
		if resp.StatusCode == http.StatusTooManyRequests ||
			(resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get("Retry-After") != "") {
			if meter != nil {
				meter.addEndpoint(req.URL.Hostname(), peer.Load(), resp)
			}
			m.noteComparisonThrottle(resp.Header.Get("Retry-After"), sourceHost, req.URL.Hostname())
			stop("provider throttled the comparison")
			resp.Body.Close()
			return nil, errComparisonCooldown
		}
		if meter != nil && req.Method == http.MethodGet && (resp.StatusCode < 300 || resp.StatusCode >= 400) {
			meter.addEndpoint(req.URL.Hostname(), peer.Load(), resp)
			if !meter.validRange(req, resp) {
				stop("source did not return the expected byte range")
				resp.Body.Close()
				return nil, errors.New("invalid diagnostic byte range")
			}
			resp.Body = meter.openBody(resp.Body)
		}
		return resp, nil
	})
	return &client
}

type comparisonRoundTripper func(*http.Request) (*http.Response, error)

func (f comparisonRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type highMeter struct {
	source    highSource
	stop      func(string)
	remaining atomic.Int64
	received  atomic.Int64
	mu        sync.Mutex
	bodies    map[*highBody]struct{}
	endpoints map[ComparisonEndpoint]struct{}
	peak      int
}

func newHighMeter(source highSource, stop func(string)) *highMeter {
	m := &highMeter{source: source, stop: stop, bodies: map[*highBody]struct{}{}, endpoints: map[ComparisonEndpoint]struct{}{}}
	m.remaining.Store(highComparisonBlock)
	return m
}

func (m *highMeter) validRange(req *http.Request, resp *http.Response) bool {
	var from, to, total, wantFrom, wantTo int64
	_, queryErr := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &wantFrom, &wantTo)
	_, rangeErr := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &total)
	encoding, tag := resp.Header.Get("Content-Encoding"), resp.Header.Get("ETag")
	return resp.StatusCode == http.StatusPartialContent && queryErr == nil && rangeErr == nil &&
		from == wantFrom && to == wantTo && from >= 0 && to >= from && to < 2*highComparisonBlock &&
		total == m.source.size && (resp.ContentLength < 0 || resp.ContentLength == to-from+1) &&
		(encoding == "" || strings.EqualFold(encoding, "identity")) &&
		(m.source.etag == "" || tag == "" || m.source.etag == tag)
}

func (m *highMeter) addEndpoint(host string, addr *net.TCPAddr, resp *http.Response) {
	endpoint := ComparisonEndpoint{Host: host, Proto: resp.Proto, Status: resp.StatusCode}
	if addr != nil {
		endpoint.Peer = "local"
		if addr.IP.IsGlobalUnicast() && !addr.IP.IsPrivate() {
			endpoint.Peer = addr.IP.String()
		}
		endpoint.Family = "IPv6"
		if addr.IP.To4() != nil {
			endpoint.Family = "IPv4"
		}
	}
	m.mu.Lock()
	m.endpoints[endpoint] = struct{}{}
	m.mu.Unlock()
}

func (m *highMeter) endpointList() []ComparisonEndpoint {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ComparisonEndpoint, 0, len(m.endpoints))
	for p := range m.endpoints {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		if a.Peer != b.Peer {
			return a.Peer < b.Peer
		}
		if a.Family != b.Family {
			return a.Family < b.Family
		}
		if a.Proto != b.Proto {
			return a.Proto < b.Proto
		}
		return a.Status < b.Status
	})
	return out
}

type highBody struct {
	io.ReadCloser
	meter *highMeter
	last  atomic.Int64
}

func (m *highMeter) openBody(body io.ReadCloser) *highBody {
	b := &highBody{ReadCloser: body, meter: m}
	m.mu.Lock()
	m.bodies[b] = struct{}{}
	m.peak = max(m.peak, len(m.bodies))
	m.mu.Unlock()
	return b
}

func (b *highBody) Read(p []byte) (int, error) {
	m := b.meter
	// Concurrent reads reserve their buffer space before entering Read, so
	// the aggregate payload cannot exceed the consented per-route budget.
	for {
		left := m.remaining.Load()
		if left <= 0 {
			m.stop("the route reached its payload allowance")
			return 0, errors.New("diagnostic payload budget exhausted")
		}
		limit := min(left, int64(len(p)))
		if m.remaining.CompareAndSwap(left, left-limit) {
			n, err := b.ReadCloser.Read(p[:limit])
			m.remaining.Add(limit - int64(n))
			if n > 0 {
				m.received.Add(int64(n))
				b.last.Store(time.Now().UnixMilli())
			}
			return n, err
		}
	}
}

func (b *highBody) Close() error {
	b.meter.mu.Lock()
	delete(b.meter.bodies, b)
	b.meter.mu.Unlock()
	return b.ReadCloser.Close()
}

type highSnapshot struct {
	received, written                 int64
	established, primed, transferring int
	peak                              int
}

func (m *highMeter) sample(now time.Time) highSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := highSnapshot{received: m.received.Load(), established: len(m.bodies), peak: m.peak}
	for body := range m.bodies {
		if last := body.last.Load(); last > 0 {
			s.primed++
			if now.UnixMilli()-last < 1000 {
				s.transferring++
			}
		}
	}
	return s
}

func (m *Manager) measureHighPhase(ctx context.Context, phase *ComparisonPhase, meters []*highMeter, runner *runner, window time.Duration, publish func(ComparisonProgress)) {
	sample := func() []highSnapshot {
		now := time.Now()
		snap := make([]highSnapshot, len(meters))
		var states []*routeState
		if runner != nil {
			states = runner.routes.all()
		}
		for i, meter := range meters {
			snap[i] = meter.sample(now)
			if runner != nil {
				snap[i].written = states[i].bytes.Load()
			}
			info := phase.Paths[i].Observed
			info.PeakEstablished = snap[i].peak
			info.EndEstablished, info.EndTransferring = snap[i].established, snap[i].transferring
		}
		return snap
	}

	setupStart := time.Now()
	setup := time.NewTimer(comparisonSetup)
	defer setup.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var baseline []highSnapshot
	var readySince time.Time
	var lastPublished time.Time
	update := func(stage string, start time.Time, limit time.Duration, current []highSnapshot) {
		live := ComparisonProgress{Stage: stage, ElapsedSeconds: time.Since(start).Seconds(), LimitSeconds: limit.Seconds()}
		for i, path := range current {
			live.Paths = append(live.Paths, ComparisonProgressPath{Network: phase.Paths[i].Network,
				Established: path.established, Transferring: path.transferring, PayloadBytes: path.received})
		}
		publish(live)
		lastPublished = time.Now()
	}
	for len(baseline) == 0 {
		select {
		case <-ctx.Done():
			phase.SetupSeconds = time.Since(setupStart).Seconds()
			phase.EndReason = highStopReason(ctx)
			sample()
			return
		case <-setup.C:
			phase.SetupSeconds = time.Since(setupStart).Seconds()
			phase.EndReason = "32 established payload streams per network did not warm up before the setup deadline"
			sample()
			return
		case now := <-tick.C:
			current := sample()
			if now.Sub(lastPublished) >= time.Second {
				update("setup", setupStart, comparisonSetup, current)
			}
			allReady := true
			for _, path := range current {
				allReady = allReady && path.established == highComparisonStreams && path.primed == highComparisonStreams &&
					path.transferring > 0 && (runner == nil || path.written > 0)
			}
			if !allReady {
				readySince = time.Time{}
			} else if readySince.IsZero() {
				readySince = now
			} else if now.Sub(readySince) >= highComparisonWarmup {
				baseline = current
			}
		}
	}
	setup.Stop()
	started := time.Now()
	update("measuring", started, window, baseline)
	phase.SetupSeconds = started.Sub(setupStart).Seconds()
	for i, path := range baseline {
		info := phase.Paths[i].Observed
		info.MinEstablished, info.MinTransferring = path.established, path.transferring
		phase.Paths[i].Established = path.established
	}
	windowTimer := time.NewTimer(window)
	defer windowTimer.Stop()
	var end []highSnapshot
	for len(end) == 0 {
		current := []highSnapshot(nil)
		select {
		case <-ctx.Done():
			phase.EndReason = highStopReason(ctx)
			end = sample()
		case <-windowTimer.C:
			end = sample()
			if ctx.Err() != nil {
				phase.EndReason = highStopReason(ctx)
			} else {
				phase.Outcome, phase.EndReason = "measured", "measurement window completed"
			}
		case <-tick.C:
			current = sample()
			if time.Since(lastPublished) >= time.Second {
				update("measuring", started, window, current)
			}
		}
		if end != nil {
			current = end
		}
		for i, path := range current {
			info := phase.Paths[i].Observed
			info.MinEstablished = min(info.MinEstablished, path.established)
			info.MinTransferring = min(info.MinTransferring, path.transferring)
		}
	}
	phase.Seconds = time.Since(started).Seconds()
	for i, path := range end {
		out := &phase.Paths[i]
		out.MeasuredBytes = path.received - baseline[i].received
		out.Transferring = path.transferring
		out.Observed.WrittenBytes = path.written - baseline[i].written
		if out.Observed.MinEstablished < highComparisonStreams || out.MeasuredBytes == 0 {
			if phase.Outcome == "measured" {
				phase.Outcome, phase.EndReason = "inconclusive", "the established count or payload did not hold throughout the window"
			}
		}
	}
	if phase.Outcome == "measured" {
		for i := range phase.Paths {
			path := &phase.Paths[i]
			path.Observed.BytesPerSecond = float64(path.MeasuredBytes) / phase.Seconds
			phase.CombinedBytesPerSecond += path.Observed.BytesPerSecond
		}
	}
}

func highStopReason(ctx context.Context) string {
	if cause := context.Cause(ctx); cause != nil && cause != context.Canceled && cause != context.DeadlineExceeded {
		return cause.Error()
	}
	return "comparison interrupted"
}

func highEndpointNote(phases []ComparisonPhase) string {
	if len(phases) != 4 {
		return "The four phases did not complete. No matched comparison is available."
	}
	initial := map[string][]ComparisonEndpoint{}
	for _, phase := range phases {
		if phase.Outcome != "measured" {
			return "At least one phase is inconclusive. No matched comparison is available."
		}
		for _, path := range phase.Paths {
			endpoints := path.Observed.Endpoints
			if len(endpoints) == 0 {
				return "Endpoint identity was unavailable. Confirm endpoint consistency before interpreting the comparison."
			}
			previous, ok := initial[path.Network]
			if !ok {
				initial[path.Network] = endpoints
				continue
			}
			if !slices.Equal(previous, endpoints) {
				return "A network used different endpoints across phases. The throughput difference cannot be isolated."
			}
		}
	}
	return "The observed endpoint sets matched across phases."
}
