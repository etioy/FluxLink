package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	comparisonStreams     = 4
	comparisonRange       = 4 << 20
	comparisonBlock       = comparisonStreams * comparisonRange
	comparisonPrimer      = 64 << 10
	comparisonSetup       = 30 * time.Second
	comparisonWindow      = 7 * time.Second
	comparisonNetworkWait = 25 * time.Second
	comparisonTimeout     = comparisonNetworkWait + 8*(comparisonSetup+comparisonWindow) + 5*time.Second
)

var errComparisonCooldown = errors.New("diagnostic provider is in Retry-After cooldown")

type PathComparisonRequest struct {
	RunID           string `json:"runId"`
	Primary         string `json:"primary"`
	Secondary       string `json:"secondary"`
	Consent         bool   `json:"consent"`
	HighConcurrency bool   `json:"highConcurrency"`
}

type ComparisonProgress struct {
	RunID          string                   `json:"runId"`
	Stage          string                   `json:"stage"`
	Phase          string                   `json:"phase,omitempty"`
	PhaseIndex     int                      `json:"phaseIndex,omitempty"`
	PhaseCount     int                      `json:"phaseCount,omitempty"`
	ElapsedSeconds float64                  `json:"elapsedSeconds,omitempty"`
	LimitSeconds   float64                  `json:"limitSeconds,omitempty"`
	Paths          []ComparisonProgressPath `json:"paths,omitempty"`
}

type ComparisonProgressPath struct {
	Network      string `json:"network"`
	Established  int    `json:"established"`
	Transferring int    `json:"transferring"`
	PayloadBytes int64  `json:"payloadBytes"`
}

type PathComparison struct {
	StartedAt    time.Time         `json:"startedAt"`
	Streams      int               `json:"streamsPerNetwork"`
	Phases       []ComparisonPhase `json:"phases"`
	Stopped      string            `json:"stopped,omitempty"`
	RetryAt      *time.Time        `json:"retryAt,omitempty"`
	EndpointNote string            `json:"endpointNote,omitempty"`
}

type ComparisonPhase struct {
	Name                   string           `json:"name"`
	SetupSeconds           float64          `json:"setupSeconds"`
	Seconds                float64          `json:"overlapSeconds"`
	Paths                  []ComparisonPath `json:"paths"`
	EndReason              string           `json:"endReason"`
	Outcome                string           `json:"outcome"`
	OriginOverlap          bool             `json:"originOverlap,omitempty"`
	RetryAt                *time.Time       `json:"retryAt,omitempty"`
	CombinedBytesPerSecond float64          `json:"combinedBytesPerSecond,omitempty"`
}

type ComparisonPath struct {
	Network       string              `json:"network"`
	Source        string              `json:"source"`
	Route         string              `json:"route"`
	Generation    int64               `json:"generation,omitempty"`
	Established   int                 `json:"establishedBeforeRead"`
	Transferring  int                 `json:"streamsWithPayload"`
	Bytes         int64               `json:"payloadBytes"`
	MeasuredBytes int64               `json:"measuredBytes"`
	Timing        PathTiming          `json:"timing"`
	Streams       []ComparisonStream  `json:"streams"`
	Observed      *HighComparisonPath `json:"observed,omitempty"`
}

type ComparisonStream struct {
	Bytes    int64         `json:"payloadBytes"`
	Host     string        `json:"effectiveHost,omitempty"`
	Response *ResponsePeer `json:"response,omitempty"`
	Error    string        `json:"error,omitempty"`
	RetryAt  *time.Time    `json:"retryAt,omitempty"`
}

// ComparePaths uses the authorized bound clients, with fixed HTTP ranges and
// no download runner, file writes, or changes to the user's network mode.
func (m *Manager) ComparePaths(ctx context.Context, req PathComparisonRequest, hold func(bool)) (PathComparison, error) {
	var report PathComparison
	if !req.Consent {
		return report, errors.New("confirm diagnostic mobile data usage first")
	}
	sources := [2]string{strings.TrimSpace(req.Primary), strings.TrimSpace(req.Secondary)}
	if req.HighConcurrency {
		sources[1] = sources[0]
	}
	var hosts [2]string
	for i, raw := range sources {
		if !strings.HasPrefix(strings.ToLower(raw), "https://") || len(raw) > 4096 || validateDownloadURL(raw, nil, false) != nil {
			return report, errors.New("enter valid HTTPS file URLs without embedded credentials")
		}
		u, _ := url.Parse(raw)
		hosts[i] = strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	}
	if !req.HighConcurrency && hosts[0] == hosts[1] {
		return report, errors.New("use file URLs from two different origin hosts")
	}
	ctx, cancel := context.WithTimeout(ctx, comparisonTimeout)
	defer cancel()
	m.mu.Lock()
	if len(m.runners) != 0 || m.readTestRunning || m.closing {
		m.mu.Unlock()
		return report, errors.New("wait until downloads and other read tests are idle")
	}
	m.readTestRunning = true
	m.cancelComparison = cancel
	m.comparisonProgress = &ComparisonProgress{RunID: req.RunID, Stage: "checking"}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.readTestRunning = false
		m.cancelComparison = nil
		m.comparisonProgress = nil
		m.mu.Unlock()
	}()
	publish := func(update ComparisonProgress) {
		update.RunID = req.RunID
		m.mu.Lock()
		m.comparisonProgress = &update
		m.mu.Unlock()
	}

	settingsOK := func() bool {
		s := m.Settings()
		if req.HighConcurrency {
			return s.independentNetworkBudgets() && s.SpeedLimit == 0 && m.ActiveCount() == 0
		}
		return s.MultiLink && s.CellularConsent && s.SpeedLimit == 0 && s.PerHostLimit >= 2*comparisonStreams &&
			s.GlobalConnectionLimit >= 2*comparisonStreams && m.ActiveCount() == 0
	}
	if !settingsOK() {
		if req.HighConcurrency {
			return report, errors.New("select Both, allow mobile data, set Global speed limit to Unlimited and both connection limits to at least 64")
		}
		return report, errors.New("select Both, allow mobile data, set Global speed limit to Unlimited and both connection limits to at least 8")
	}
	publish(ComparisonProgress{Stage: "networks", LimitSeconds: comparisonNetworkWait.Seconds()})
	if hold != nil {
		hold(true)
		defer hold(false)
	}
	available := func(preferred [2]*Route) [2]*Route {
		if !settingsOK() {
			return [2]*Route{}
		}
		routes, err := m.routesFor(&Job{URL: sources[0]})
		if err != nil {
			return [2]*Route{}
		}
		return chooseComparisonRoutes(routes, preferred)
	}
	started := time.Now()
	routes := available([2]*Route{})
	lastPublished := started
	for (routes[0] == nil || routes[1] == nil) && settingsOK() &&
		time.Since(started) < comparisonNetworkWait && sleepCtx(ctx, 200*time.Millisecond) {
		routes = available([2]*Route{})
		if time.Since(lastPublished) >= time.Second {
			publish(ComparisonProgress{Stage: "networks", ElapsedSeconds: time.Since(started).Seconds(),
				LimitSeconds: comparisonNetworkWait.Seconds()})
			lastPublished = time.Now()
		}
	}
	if routes[0] == nil || routes[1] == nil {
		if ctx.Err() != nil {
			return PathComparison{Phases: []ComparisonPhase{}, Stopped: "Comparison interrupted before both networks were ready."}, nil
		}
		if !settingsOK() {
			return report, errors.New("a download started or the comparison settings changed while waiting for the networks")
		}
		if routes[0] == nil && routes[1] == nil {
			return report, errors.New("Android did not provide either an eligible Wi-Fi or mobile data route before the diagnostic timed out")
		}
		if routes[0] == nil {
			return report, errors.New("Android provided mobile data but Wi-Fi did not become eligible before the diagnostic timed out")
		}
		return report, errors.New("Android provided Wi-Fi but mobile data did not become eligible before the diagnostic timed out")
	}
	go func() {
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				now := available(routes)
				if now[0] == nil || now[1] == nil {
					cancel()
					return
				}
			}
		}
	}()
	if req.HighConcurrency {
		return m.compareHigh(ctx, routes, sources[0], highComparisonWindow, publish), nil
	}
	// -1 denotes a path left idle for this diagnostic phase only.
	plan := []struct {
		name    string
		sources [2]int
	}{
		{"Wi-Fi solo A", [2]int{0, -1}}, {"Mobile solo B", [2]int{-1, 1}},
		{"Both on A", [2]int{0, 0}}, {"Wi-Fi A + Mobile B", [2]int{0, 1}},
		{"Mobile solo A", [2]int{-1, 0}}, {"Wi-Fi solo B", [2]int{1, -1}},
		{"Both on B", [2]int{1, 1}}, {"Wi-Fi B + Mobile A", [2]int{1, 0}},
	}
	report = PathComparison{StartedAt: time.Now().UTC(), Streams: comparisonStreams, Phases: []ComparisonPhase{}}
	for i, phase := range plan {
		if ctx.Err() != nil {
			report.Stopped = "Network or policy changed, a download started, or the test was cancelled or timed out."
			break
		}
		report.Phases = append(report.Phases, m.comparePhase(ctx, phase.name, routes, sources, phase.sources,
			comparisonPhaseProgress(publish, phase.name, i+1, len(plan))))
	}
	return report, nil
}

func chooseComparisonRoutes(routes []Route, preferred [2]*Route) [2]*Route {
	var found [2]*Route
	for i, kind := range []string{"wifi", "cellular"} {
		for j := range routes {
			route := &routes[j]
			if route.Kind != kind || route.Client == nil {
				continue
			}
			if pinned := preferred[i]; pinned != nil &&
				(pinned.ID != route.ID || pinned.Generation != route.Generation || pinned.Client != route.Client) {
				continue
			}
			found[i] = route
			break
		}
	}
	return found
}

func (m *Manager) PathComparisonProgress(runID string) *ComparisonProgress {
	m.mu.Lock()
	defer m.mu.Unlock()
	if runID == "" || m.comparisonProgress == nil || m.comparisonProgress.RunID != runID {
		return nil
	}
	return m.comparisonProgress
}

func comparisonPhaseProgress(publish func(ComparisonProgress), name string, index, count int) func(ComparisonProgress) {
	return func(update ComparisonProgress) {
		if publish != nil {
			update.Phase, update.PhaseIndex, update.PhaseCount = name, index, count
			publish(update)
		}
	}
}

func (m *Manager) CancelPathComparison() bool {
	m.mu.Lock()
	cancel := m.cancelComparison
	m.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (m *Manager) comparisonRetryAt(host string) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if until := m.comparisonCooldowns[host]; time.Now().Before(until) {
		return until
	}
	delete(m.comparisonCooldowns, host)
	return time.Time{}
}

func (m *Manager) noteComparisonThrottle(retryAfter string, hosts ...string) time.Time {
	now := time.Now()
	// Skip this provider for the rest of the suite even when it asks for a
	// shorter delay. A longer server-provided delay takes precedence.
	until := now.Add(comparisonTimeout)
	if when, err := http.ParseTime(retryAfter); err == nil {
		if when.After(until) {
			until = when
		}
	} else if seconds, err := strconv.ParseUint(strings.TrimSpace(retryAfter), 10, 64); err == nil {
		const maxSeconds = uint64((1<<63 - 1) / time.Second)
		if when := now.Add(time.Duration(min(seconds, maxSeconds)) * time.Second); when.After(until) {
			until = when
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.comparisonCooldowns == nil {
		m.comparisonCooldowns = make(map[string]time.Time)
	}
	for host, deadline := range m.comparisonCooldowns {
		if !now.Before(deadline) {
			delete(m.comparisonCooldowns, host)
		}
	}
	for _, host := range hosts {
		if host == "" {
			continue
		}
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if previous := m.comparisonCooldowns[host]; previous.After(until) {
			until = previous
		}
		m.comparisonCooldowns[host] = until
	}
	return until
}

type comparisonRead struct {
	result ComparisonStream
	bytes  atomic.Int64
}

func (p *comparisonRead) Write(b []byte) (int, error) {
	p.bytes.Add(int64(len(b)))
	return len(b), nil
}

func (m *Manager) comparePhase(ctx context.Context, name string, routes [2]*Route, sources [2]string, assignments [2]int, publish func(ComparisonProgress)) ComparisonPhase {
	if publish != nil {
		publish(ComparisonProgress{Stage: "setup", LimitSeconds: comparisonSetup.Seconds()})
	}
	phase := ComparisonPhase{Name: name, Outcome: "inconclusive", EndReason: "setup failed", Paths: []ComparisonPath{}}
	for _, source := range assignments {
		if source >= 0 {
			if until := m.comparisonRetryAt(jobHost(sources[source])); !until.IsZero() {
				phase.EndReason, phase.RetryAt = "skipped during provider cooldown", &until
				return phase
			}
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	before := time.Now()
	startRead := make(chan struct{})
	ready := make(chan bool, 2*comparisonStreams)
	ended := make(chan bool, 2*comparisonStreams)
	var workers sync.WaitGroup
	var states []*routeState
	var reads []*[comparisonStreams]comparisonRead
	for path, source := range assignments {
		if source < 0 {
			continue
		}
		route := *routes[path]
		client := *route.Client
		redirect := client.CheckRedirect
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if until := m.comparisonRetryAt(req.URL.Hostname()); !until.IsZero() {
				return errComparisonCooldown
			}
			if redirect != nil {
				return redirect(req, via)
			}
			return SafeRedirect(req, via)
		}
		route.Client = &client
		rt := &routeState{Route: route}
		group := new([comparisonStreams]comparisonRead)
		states, reads = append(states, rt), append(reads, group)
		phase.Paths = append(phase.Paths, ComparisonPath{Network: rt.Kind, Route: rt.ID, Generation: rt.Generation, Source: []string{"A", "B"}[source]})
		for i := range group {
			workers.Add(1)
			go func() {
				defer workers.Done()
				m.compareRead(ctx, rt, sources[source], path, i, &group[i], startRead, ready, ended)
			}()
		}
	}
	allReady := true
	setup := time.NewTimer(comparisonSetup)
waitForSetup:
	for range len(reads) * comparisonStreams {
		select {
		case ok := <-ready:
			if !ok {
				allReady = false
				break waitForSetup
			}
		case <-setup.C:
			phase.EndReason = "connection setup deadline reached"
			allReady = false
			break waitForSetup
		case <-ctx.Done():
			phase.EndReason = "test interrupted"
			allReady = false
			break waitForSetup
		}
	}
	setup.Stop()
	phase.SetupSeconds = time.Since(before).Seconds()
	baseline := make([]int64, len(reads))
	if allReady && ctx.Err() == nil {
		for i, group := range reads {
			for j := range group {
				baseline[i] += group[j].bytes.Load()
			}
		}
		started := time.Now()
		close(startRead)
		if publish != nil {
			publish(ComparisonProgress{Stage: "measuring", LimitSeconds: comparisonWindow.Seconds()})
		}
		window := time.NewTimer(comparisonWindow)
		select {
		case complete := <-ended:
			phase.EndReason = comparisonEndReason(complete)
		case <-window.C:
			select {
			case complete := <-ended:
				phase.EndReason = comparisonEndReason(complete)
			case <-ctx.Done():
				phase.EndReason = "test interrupted"
			default:
				phase.Outcome, phase.EndReason = "measured", "measurement window completed"
			}
		case <-ctx.Done():
			phase.EndReason = "test interrupted"
		}
		window.Stop()
		phase.Seconds = time.Since(started).Seconds()
	}
	for i, group := range reads {
		for j := range group {
			phase.Paths[i].Streams = append(phase.Paths[i].Streams, ComparisonStream{Bytes: group[j].bytes.Load()})
		}
	}
	cancel()
	workers.Wait()
	for i, rt := range states {
		path := &phase.Paths[i]
		path.Established = 0
		path.Timing = rt.timeStats.snapshot()
		for j := range reads[i] {
			read := &reads[i][j]
			if read.result.Error == "" {
				path.Established++
			}
			read.result.Bytes = path.Streams[j].Bytes
			if retry := read.result.RetryAt; retry != nil &&
				(phase.RetryAt == nil || retry.After(*phase.RetryAt)) {
				phase.Outcome, phase.EndReason, phase.RetryAt = "inconclusive", "provider throttled the comparison", retry
			}
			if read.result.Bytes > 0 {
				path.Transferring++
			}
			if phase.Outcome == "measured" {
				switch {
				case read.result.Bytes >= comparisonRange:
					phase.Outcome, phase.EndReason = "inconclusive", comparisonEndReason(true)
				case read.result.Bytes == comparisonPrimer:
					phase.Outcome, phase.EndReason = "inconclusive", "a stream delivered no payload during the sustained window"
				}
			}
			path.Bytes += read.result.Bytes
			path.Streams[j] = read.result
		}
		path.MeasuredBytes = path.Bytes - baseline[i]
		if phase.Seconds == 0 {
			path.MeasuredBytes = 0
		}
	}
	if len(phase.Paths) == 2 && phase.Paths[0].Source != phase.Paths[1].Source {
		for _, a := range phase.Paths[0].Streams {
			for _, b := range phase.Paths[1].Streams {
				if (a.Host != "" && strings.EqualFold(a.Host, b.Host)) ||
					(a.Response != nil && b.Response != nil && a.Response.Peer != "" &&
						a.Response.Peer != "local" && a.Response.Peer != "unknown" && a.Response.Peer == b.Response.Peer) {
					phase.OriginOverlap = true
				}
			}
		}
	}
	if phase.OriginOverlap && phase.Outcome == "measured" {
		phase.Outcome, phase.EndReason = "inconclusive", "independent endpoints were not established"
	}
	return phase
}

func comparisonEndReason(reachedLimit bool) string {
	if reachedLimit {
		return "a stream reached its byte allowance before the sustained window ended"
	}
	return "a stream ended early"
}

func (m *Manager) compareRead(ctx context.Context, rt *routeState, raw string, path, stream int, sample *comparisonRead, gate <-chan struct{}, ready, ended chan<- bool) {
	host := jobHost(raw)
	if !m.acquireConnection(ctx, host, rt.Kind) {
		sample.result.Error = "connection permit unavailable"
		ready <- false
		return
	}
	defer m.releaseConnection(host, rt.Kind)
	if until := m.comparisonRetryAt(host); !until.IsZero() {
		sample.result.Error, sample.result.RetryAt = errComparisonCooldown.Error(), &until
		ready <- false
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		sample.result.Error = "invalid request"
		ready <- false
		return
	}
	start := int64(path*comparisonBlock + stream*comparisonRange)
	end := start + comparisonRange - 1
	applyHeadersForURL(req, nil, raw)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	resp, trace, finish, err := rt.request(req, true)
	defer finish()
	if err != nil {
		sample.result.Error = "bound HTTP request failed"
		if errors.Is(err, errComparisonCooldown) {
			sample.result.Error = errComparisonCooldown.Error()
		}
		ready <- false
		return
	}
	defer resp.Body.Close()
	sample.result.Response = trace.peer.Load()
	if resp.Request != nil && resp.Request.URL != nil {
		sample.result.Host = resp.Request.URL.Hostname()
	}
	retryAfter := resp.Header.Get("Retry-After")
	if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusServiceUnavailable && retryAfter != "") {
		until := m.noteComparisonThrottle(retryAfter, host, sample.result.Host)
		sample.result.RetryAt = &until
		sample.result.Error = "server throttled the diagnostic request"
		ready <- false
		return
	}
	var from, to, total int64
	n, rangeErr := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &total)
	encoding := resp.Header.Get("Content-Encoding")
	if resp.StatusCode != http.StatusPartialContent || rangeErr != nil || n != 3 || from != start ||
		to != end || total < 2*comparisonBlock || (encoding != "" && !strings.EqualFold(encoding, "identity")) {
		sample.result.Error = "server did not provide the requested HTTPS file range"
		ready <- false
		return
	}
	if _, err := io.CopyN(sample, resp.Body, comparisonPrimer); err != nil {
		sample.result.Error = "server closed the initial body early"
		ready <- false
		return
	}
	ready <- true
	select {
	case <-ctx.Done():
		return
	case <-gate:
	}
	_, err = io.CopyN(sample, resp.Body, comparisonRange-comparisonPrimer)
	ended <- (err == nil)
}
