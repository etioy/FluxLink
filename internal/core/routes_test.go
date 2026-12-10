package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeRouter hands every download the same fixed routes.
type fakeRouter struct{ routes []Route }

func (f fakeRouter) Routes(string) ([]Route, error) { return f.routes, nil }

type changingRouter struct{ routes atomic.Pointer[[]Route] }

func (r *changingRouter) Routes(string) ([]Route, error) {
	return *r.routes.Load(), nil
}

type testRouteTransport string

func (route testRouteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("X-Test-Route", string(route))
	return http.DefaultTransport.RoundTrip(req)
}

func TestRangedRedirectReusedPerRouteAndRefreshed(t *testing.T) {
	data := randomData(12)
	payload := &testServer{data: data}
	var generation atomic.Int32
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Test-Auth") != "" {
			t.Error("origin credential reached the CDN")
		}
		if req.UserAgent() != DefaultUserAgent {
			t.Error("redirect and direct range requests must use the same default user agent")
		}
		if req.URL.Path == "/wifi/0" && generation.Load() > 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		payload.ServeHTTP(w, req)
	}))
	defer cdn.Close()
	var wifiLookups, cellLookups atomic.Int32
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Test-Auth") != "origin-only" {
			t.Error("origin credentials missing")
		}
		route := req.Header.Get("X-Test-Route")
		if route == "wifi" {
			wifiLookups.Add(1)
		} else {
			cellLookups.Add(1)
		}
		http.Redirect(w, req, fmt.Sprintf("%s/%s/%d", cdn.URL, route, generation.Load()), http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	boundClient := func(route string) *http.Client {
		return &http.Client{
			Transport: httpRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == strings.TrimPrefix(origin.URL, "https://") {
					req = req.Clone(req.Context())
					req.Header.Set("X-Test-Route", route)
				}
				return origin.Client().Transport.RoundTrip(req)
			}),
			CheckRedirect: SafeRedirect,
		}
	}
	job := &Job{ID: "redirect", URL: origin.URL, Size: int64(len(data)), ETag: `"v1"`, Headers: map[string]string{
		"X-Test-Auth": "origin-only", "User-Agent": "origin-specific",
	}}
	r := newRunner(NewManager(nil, nil), job)
	defer r.cancel()
	r.routes = newRouteSet(r.ctx, []Route{
		{ID: "wifi", Client: boundClient("wifi")},
		{ID: "cell", Client: boundClient("cell")},
	})
	path := filepath.Join(t.TempDir(), "file.part")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for i, route := range []int{0, 0, 1, 1, 0, 0} {
		if i == 4 {
			generation.Add(1)
		}
		seg := &Segment{Start: int64(2 * i), End: int64(2*i + 1)}
		if err := r.fetchOnce(file, job, seg, r.routes.list[route], seg.Start, seg.End); err != nil {
			t.Fatal(err)
		}
	}
	if wifiLookups.Load() != 2 || cellLookups.Load() != 1 {
		t.Fatalf("unexpected redirects: Wi-Fi %d, cellular %d", wifiLookups.Load(), cellLookups.Load())
	}
	checkFile(t, path, data)
}

type httpRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f httpRoundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStreamingPreviewDoesNotOverrideRangedRoute(t *testing.T) {
	data := randomData(4 << 20)
	wifi, cell := &testServer{data: data, noRanges: true}, &testServer{data: data}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Test-Route") == "cell" {
			if req.Method == http.MethodHead {
				time.Sleep(100 * time.Millisecond)
			}
			cell.ServeHTTP(w, req)
			return
		}
		wifi.ServeHTTP(w, req)
	}))
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: &http.Client{Transport: testRouteTransport("wifi")}},
		{ID: "cell", Kind: "cellular", Client: &http.Client{Transport: testRouteTransport("cell")}},
	}})
	job, err := m.Add(AddRequest{URL: srv.URL + "/mixed.bin", Connections: 4})
	if err != nil {
		t.Fatal(err)
	}
	done := waitStatus(t, m, job.ID, StatusCompleted, 15*time.Second)
	if !done.Resumable || done.SingleConn {
		t.Fatal("streaming-only Wi-Fi probe disabled working cellular ranges")
	}
	for _, segment := range done.Segments {
		if segment.Path == "cell" && segment.Done > 0 {
			checkFile(t, filepath.Join(dir, "mixed.bin"), data)
			return
		}
	}
	t.Fatal("cellular did not receive payload work")
}

func TestSingleStreamUsesFirstSuccessfulRoute(t *testing.T) {
	data := randomData(1 << 20)
	inner := &testServer{data: data, noRanges: true}
	var wifiStreams, cellStreams atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		wifi := req.Header.Get("X-Test-Route") == "wifi"
		if wifi && req.Method == http.MethodHead {
			time.Sleep(100 * time.Millisecond)
		}
		if req.Method == http.MethodGet && req.Header.Get("Range") == "" {
			if wifi {
				wifiStreams.Add(1)
			} else {
				cellStreams.Add(1)
			}
		}
		inner.ServeHTTP(w, req)
	}))
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: &http.Client{Transport: testRouteTransport("wifi")}},
		{ID: "cell", Kind: "cellular", Client: &http.Client{Transport: testRouteTransport("cell")}},
	}})
	job, err := m.Add(AddRequest{URL: srv.URL + "/stream.bin", Connections: 4})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, job.ID, StatusCompleted, 15*time.Second)
	if wifiStreams.Load() != 0 || cellStreams.Load() != 1 {
		t.Fatalf("unexpected full transfers: Wi-Fi %d, cellular %d", wifiStreams.Load(), cellStreams.Load())
	}
	checkFile(t, filepath.Join(dir, "stream.bin"), data)
}

func TestNetworkCanRejoinSegmentedTransfer(t *testing.T) {
	data := randomData(18 << 20)
	srv := httptest.NewServer(&testServer{data: data})
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	wifi := Route{ID: "wifi", Kind: "wifi", Label: "Wi-Fi",
		Client: &http.Client{Transport: &slowTransport{delayPerChunk: 8 * time.Millisecond}}}
	first := &slowTransport{delayPerChunk: 9 * time.Millisecond}
	cell := Route{ID: "cell", Kind: "cellular", Label: "Cellular", Client: &http.Client{Transport: first}}
	r := &changingRouter{}
	r.routes.Store(&[]Route{wifi})
	settings := m.Settings()
	settings.PerHostLimit, settings.GlobalConnectionLimit = 2, 2
	m.UpdateSettings(settings)
	m.SetRouter(r)
	job, err := m.Add(AddRequest{URL: srv.URL + "/roaming.bin", Connections: 2})
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for !condition() {
			if time.Now().After(deadline) {
				t.Fatal("route transition did not occur")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor(func() bool {
		m.connMu.Lock()
		defer m.connMu.Unlock()
		return m.connTotal == 2
	})
	r.routes.Store(&[]Route{wifi, cell})
	waitFor(func() bool { return first.requests.Load() >= 1 })
	r.routes.Store(&[]Route{wifi})
	waitFor(func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		runner := m.runners[job.ID]
		if runner == nil || runner.routesPtr.Load() == nil {
			return false
		}
		alive := runner.routesPtr.Load().alive()
		return len(alive) == 1 && alive[0].ID == wifi.ID
	})
	recovered := &slowTransport{delayPerChunk: 2 * time.Millisecond}
	cell.Client = &http.Client{Transport: recovered}
	r.routes.Store(&[]Route{wifi, cell})
	waitFor(func() bool { return recovered.requests.Load() > 0 })
	waitStatus(t, m, job.ID, StatusCompleted, 20*time.Second)
	checkFile(t, filepath.Join(dir, "roaming.bin"), data)
}

// Hold response bodies at a known point while routes change, then let the
// same requests finish at representative per-route rates.
type reconnectTransport struct {
	base   *http.Transport
	gate   <-chan struct{}
	delay  time.Duration
	active atomic.Int32
	closed atomic.Int32
}

func (p *reconnectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := p.base.RoundTrip(req)
	if err == nil && req.Method == http.MethodGet && resp.StatusCode == http.StatusPartialContent {
		p.active.Add(1)
		resp.Body = &reconnectBody{ReadCloser: resp.Body, ctx: req.Context(), transport: p}
	}
	return resp, err
}

type reconnectBody struct {
	io.ReadCloser
	ctx       context.Context
	transport *reconnectTransport
	started   bool
}

func (b *reconnectBody) Read(p []byte) (int, error) {
	if b.started {
		select {
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		case <-b.transport.gate:
		}
	} else {
		b.started = true
		p = p[:min(len(p), 8<<10)]
	}
	n, err := b.ReadCloser.Read(p)
	if n > 0 && !sleepCtx(b.ctx, b.transport.delay*time.Duration(n)/chunkSize) {
		return n, b.ctx.Err()
	}
	return n, err
}

func (b *reconnectBody) Close() error {
	b.transport.active.Add(-1)
	b.transport.closed.Add(1)
	return b.ReadCloser.Close()
}

func TestBothModeRestoresIndependentWorkersAfterRepeatedDisconnects(t *testing.T) {
	data := randomData(72 << 20)
	for _, tc := range []struct {
		name  string
		delay time.Duration
		order []int
	}{
		{"symmetric", 8 * time.Millisecond, []int{0, 1}},
		{"slower cellular", 30 * time.Millisecond, []int{1, 0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(&testServer{data: data})
			defer srv.Close()
			m, dir, cancel := newTestManager(t)
			defer cancel()
			defer m.Shutdown()
			gate := make(chan struct{})
			kinds := []string{"wifi", "cellular"}
			labels := []string{"Wi-Fi", "Cellular"}
			newRoute := func(i int) (Route, *reconnectTransport) {
				p := &reconnectTransport{base: http.DefaultTransport.(*http.Transport).Clone(), gate: gate, delay: 8 * time.Millisecond}
				if i == 1 {
					p.delay = tc.delay
				}
				t.Cleanup(p.base.CloseIdleConnections)
				rt := Route{ID: kinds[i], Kind: kinds[i], Label: labels[i], Client: &http.Client{Transport: p}, Close: p.base.CloseIdleConnections}
				return rt, p
			}
			wifi, w := newRoute(0)
			cell, c := newRoute(1)
			routes := [2]Route{wifi, cell}
			paths := [2]*reconnectTransport{w, c}
			router := &changingRouter{}
			router.routes.Store(&[]Route{wifi, cell})
			m.SetRouter(router)
			settings := m.Settings()
			settings.MultiLink, settings.CellularConsent = true, true
			settings.Links = []string{"kind:wifi", "kind:cellular"}
			settings.PerHostLimit, settings.GlobalConnectionLimit = 64, 64
			m.UpdateSettings(settings)
			job, err := m.Add(AddRequest{URL: srv.URL + "/reconnect.bin", Connections: 32})
			if err != nil {
				t.Fatal(err)
			}
			waitFor := func(wantWiFi, wantCell int32) {
				t.Helper()
				deadline := time.Now().Add(8 * time.Second)
				for time.Now().Before(deadline) {
					m.connMu.Lock()
					total := m.connTotal
					m.connMu.Unlock()
					m.mu.Lock()
					runner := m.runners[job.ID]
					m.mu.Unlock()
					if paths[0].active.Load() == wantWiFi && paths[1].active.Load() == wantCell &&
						total == int(wantWiFi+wantCell) && runner != nil && runner.downloaded.Load() > 0 {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("established Wi-Fi/cellular requests = %d/%d, want %d/%d",
					paths[0].active.Load(), paths[1].active.Load(), wantWiFi, wantCell)
			}
			waitFor(32, 32)
			for step, lost := range tc.order {
				other := 1 - lost
				survivorClosed := paths[other].closed.Load()
				router.routes.Store(&[]Route{routes[other]})
				want := [2]int32{32, 32}
				want[lost] = 0
				waitFor(want[0], want[1])
				if step%2 == 0 {
					// A new Android generation gets a new HTTP client.
					routes[lost], paths[lost] = newRoute(lost)
				}
				router.routes.Store(&[]Route{routes[0], routes[1]})
				waitFor(32, 32)
				if paths[other].closed.Load() != survivorClosed {
					t.Fatalf("surviving %s requests were interrupted", kinds[other])
				}
			}
			close(gate)
			waitStatus(t, m, job.ID, StatusCompleted, 20*time.Second)
			checkFile(t, filepath.Join(dir, "reconnect.bin"), data)
		})
	}
}

func TestResumeSpeedUsesNewPayloadAndResetsWhenWaiting(t *testing.T) {
	start := time.Now()
	resumed := newRunner(nil, &Job{ID: "resume", Downloaded: 32 << 20})
	defer resumed.cancel()
	rs := newRouteSet(resumed.ctx, []Route{{ID: "w", Kind: "wifi"}, {ID: "c", Kind: "cellular"}})
	for _, p := range rs.list {
		p.sample.at = start
		p.conns.Store(1)
	}
	if resumed.downloaded.Load() != 32<<20 {
		t.Fatal("resume lost its checkpoint")
	}
	if got := rs.stats(start.Add(time.Second), false)[0].Speed; got != 0 {
		t.Fatalf("paused speed %v", got)
	}
	rs.list[0].bytes.Add(1024)
	rs.list[1].bytes.Add(2048)
	got := rs.stats(start.Add(2*time.Second), true)
	if got[0].Speed != 1024 || got[1].Speed != 2048 {
		t.Fatalf("resume counted old bytes: %+v", got)
	}
	if got := rs.stats(start.Add(3*time.Second), true); got[0].Speed+got[1].Speed != 0 {
		t.Fatalf("nonzero waiting speed: %+v", got)
	}
}

// slowTransport throttles response bodies, simulating a slower link.
type slowTransport struct {
	delayPerChunk time.Duration
	requests      atomic.Int32
}

func (s *slowTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s.requests.Add(1)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && s.delayPerChunk > 0 {
		resp.Body = &slowBody{ReadCloser: resp.Body, d: s.delayPerChunk}
	}
	return resp, err
}

type slowBody struct {
	io.ReadCloser
	d time.Duration
}

func (b *slowBody) Read(p []byte) (int, error) {
	time.Sleep(b.d)
	if len(p) > 16<<10 {
		p = p[:16<<10]
	}
	return b.ReadCloser.Read(p)
}

// forbidden rejects every request, like a CDN that locks links to one IP.
type forbidden struct{ calls atomic.Int32 }

func (f *forbidden) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return &http.Response{StatusCode: 403, Status: "403 Forbidden", Body: http.NoBody, Header: http.Header{}, Request: req}, nil
}

func TestCombinedInitialRequestsHaveDisjointRanges(t *testing.T) {
	data := randomData(8 << 20)
	payload := &testServer{data: data}
	ranges := make(chan string, 4)
	release := make(chan struct{})
	var gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && gets.Add(1) <= 4 {
			ranges <- req.Header.Get("Range")
			select {
			case <-release:
			case <-req.Context().Done():
				return
			}
		}
		payload.ServeHTTP(w, req)
	}))
	defer server.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: server.Client()},
		{ID: "cell", Kind: "cellular", Client: server.Client()},
	}})
	j, err := m.Add(AddRequest{URL: server.URL + "/combined.bin", Connections: 2})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for range 4 {
		select {
		case value := <-ranges:
			seen[value] = true
		case <-time.After(5 * time.Second):
			t.Fatal("initial requests did not start concurrently")
		}
	}
	for i := range 4 {
		if !seen[fmt.Sprintf("bytes=%d-%d", i*len(data)/4, (i+1)*len(data)/4-1)] {
			t.Fatalf("unexpected initial ranges: %v", seen)
		}
	}
	unblock()
	waitStatus(t, m, j.ID, StatusCompleted, 10*time.Second)
	checkFile(t, filepath.Join(dir, "combined.bin"), data)
}

func TestCompareSingleAndCombinedTransfer(t *testing.T) {
	data := randomData(16 << 20)
	server := httptest.NewServer(&testServer{data: data})
	defer server.Close()
	wifi := Route{ID: "wifi", Kind: "wifi", Label: "Wi-Fi", Client: &http.Client{Transport: &slowTransport{delayPerChunk: 4 * time.Millisecond}}}
	cell := Route{ID: "cell", Kind: "cellular", Label: "Cellular", Client: &http.Client{Transport: &slowTransport{delayPerChunk: 8 * time.Millisecond}}}
	for _, routes := range [][]Route{{wifi}, {cell}, {wifi, cell}} {
		m, dir, cancel := newTestManager(t)
		m.SetRouter(fakeRouter{routes: routes})
		start := time.Now()
		job, err := m.Add(AddRequest{URL: server.URL + "/sample.bin", Connections: 2})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		waitStatus(t, m, job.ID, StatusCompleted, 30*time.Second)
		t.Logf("%s to %s (%d routes): %.2f MiB/s", routes[0].Kind, routes[len(routes)-1].Kind, len(routes), 16/time.Since(start).Seconds())
		m.Shutdown()
		cancel()
		checkFile(t, filepath.Join(dir, "sample.bin"), data)
	}
}

func TestTwoRoutesShareTheWork(t *testing.T) {
	data := randomData(16 << 20)
	srv := httptest.NewServer(&testServer{data: data})
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()

	// ~5 MB/s vs ~1 MB/s per connection.
	fast := &slowTransport{delayPerChunk: 3 * time.Millisecond}
	slow := &slowTransport{delayPerChunk: 15 * time.Millisecond}
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "eth0", Label: "Ethernet (eth0)", Kind: "ethernet", Client: &http.Client{Transport: fast}},
		{ID: "wlan0", Label: "Wi-Fi (wlan0)", Kind: "wifi", Client: &http.Client{Transport: slow}},
	}})
	var sawPaths atomic.Bool
	m.SetEmitter(emitFunc(func(ev string, data any) {
		if ev == EventProgress {
			for _, p := range data.([]Progress) {
				if len(p.Paths) == 2 {
					sawPaths.Store(true)
				}
			}
		}
	}))

	j, _ := m.Add(AddRequest{URL: srv.URL + "/two.bin", Connections: 3})
	done := waitStatus(t, m, j.ID, StatusCompleted, 30*time.Second)
	checkFile(t, filepath.Join(dir, "two.bin"), data)
	if fast.requests.Load() < 2 || slow.requests.Load() < 2 {
		t.Fatalf("both routes should carry range requests: fast=%d slow=%d", fast.requests.Load(), slow.requests.Load())
	}
	paths := map[string]int{}
	for _, s := range done.Segments {
		paths[s.Path]++
	}
	if paths["eth0"] == 0 || paths["wlan0"] == 0 {
		t.Fatalf("segments should be tagged with both routes: %v", paths)
	}
	// Work stealing moves work to the faster link: it ends up with more bytes.
	var fastBytes, slowBytes int64
	for _, s := range done.Segments {
		if s.Path == "eth0" {
			fastBytes += s.Done
		} else {
			slowBytes += s.Done
		}
	}
	if fastBytes <= slowBytes {
		t.Fatalf("fast link should carry more: eth0=%d wlan0=%d", fastBytes, slowBytes)
	}
	t.Logf("bytes per route: eth0=%d MiB wlan0=%d MiB, segments %v", fastBytes>>20, slowBytes>>20, paths)
	if !sawPaths.Load() {
		t.Fatal("progress events should include per-route stats")
	}
}

func TestBrokenRouteIsDroppedNotFatal(t *testing.T) {
	data := randomData(6 << 20)
	srv := httptest.NewServer(&testServer{data: data})
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()

	bad := &forbidden{}
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "eth0", Label: "Ethernet", Client: &http.Client{}},
		{ID: "hotspot", Label: "Phone hotspot", Client: &http.Client{Transport: bad}},
	}})
	j, _ := m.Add(AddRequest{URL: srv.URL + "/locked.bin", Connections: 4})
	done := waitStatus(t, m, j.ID, StatusCompleted, 30*time.Second)
	checkFile(t, filepath.Join(dir, "locked.bin"), data)
	if bad.calls.Load() == 0 {
		t.Fatal("the broken route was never tried")
	}
	for _, s := range done.Segments {
		if s.Path == "hotspot" && s.Done > 0 {
			t.Fatalf("no bytes should come from the broken route: %+v", s)
		}
	}
}

func TestProbeFallsBackToWorkingRoute(t *testing.T) {
	data := randomData(2 << 20)
	srv := httptest.NewServer(&testServer{data: data})
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "dead", Label: "Dead link", Client: &http.Client{Transport: &forbidden{}}},
		{ID: "ok", Label: "Working link", Client: &http.Client{}},
	}})
	j, _ := m.Add(AddRequest{URL: srv.URL + "/p.bin"})
	waitStatus(t, m, j.ID, StatusCompleted, 20*time.Second)
	checkFile(t, filepath.Join(dir, "p.bin"), data)
}

func TestGlobalAndPerHostConnectionLimits(t *testing.T) {
	m := NewManager(nil, nil)
	ctx := context.Background()
	s := m.settingsCopy()
	s.GlobalConnectionLimit = 2
	s.PerHostLimit = 1
	m.UpdateSettings(s)
	blocked, cancelBlocked := context.WithCancel(ctx)
	cancelBlocked()
	if !m.acquireConnection(ctx, "a.example", "") {
		t.Fatal("first connection rejected")
	}
	if m.acquireConnection(blocked, "a.example", "") {
		t.Fatal("per-host limit not enforced")
	}
	if !m.acquireConnection(ctx, "b.example", "") {
		t.Fatal("global limit rejected second host")
	}
	if m.acquireConnection(blocked, "c.example", "") {
		t.Fatal("global limit not enforced")
	}
	m.releaseConnection("a.example", "")
	m.releaseConnection("b.example", "")
}

func TestRaisedHostLimitAddsWorkersWithoutRestart(t *testing.T) {
	const size = 64 << 20
	var active atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		if req.Method == http.MethodHead {
			w.Header().Set("Content-Length", fmt.Sprint(size))
			return
		}
		var start, end int64
		if _, err := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.WriteHeader(http.StatusPartialContent)
		active.Add(1)
		defer active.Add(-1)
		_, _ = w.Write([]byte{0})
		w.(http.Flusher).Flush()
		<-req.Context().Done()
	}))
	defer server.Close()
	m, _, cancel := newTestManager(t)
	defer cancel()
	defer m.Shutdown()
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: server.Client()},
		{ID: "cell", Kind: "cellular", Client: server.Client()},
	}})
	settings := m.Settings()
	settings.PerHostLimit, settings.GlobalConnectionLimit = 16, 32
	m.UpdateSettings(settings)
	job, err := m.Add(AddRequest{URL: server.URL + "/cap.bin", Connections: 16})
	if err != nil {
		t.Fatal(err)
	}
	waitConnections := func(want int32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for active.Load() != want && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if got := active.Load(); got != want {
			t.Fatalf("active HTTP requests = %d, want %d", got, want)
		}
	}
	waitConnections(16)
	m.mu.Lock()
	runnerBefore := m.runners[job.ID]
	m.mu.Unlock()
	settings.PerHostLimit = 32
	m.UpdateSettings(settings)
	waitConnections(32)
	saved, ok := m.Job(job.ID)
	if !ok || saved.Connections != 16 {
		t.Fatal("the download's saved connection limit changed")
	}
	m.mu.Lock()
	runnerAfter := m.runners[job.ID]
	m.mu.Unlock()
	if runnerBefore == nil || runnerAfter != runnerBefore || runnerAfter.downloaded.Load() == 0 {
		t.Fatal("raising the connection limit replaced the download runner or lost its progress")
	}
}

func TestIndependentNetworkPermits(t *testing.T) {
	m := NewManager(nil, nil)
	settings := m.Settings()
	settings.MultiLink, settings.CellularConsent = true, true
	settings.Links = []string{"kind:wifi", "kind:cellular"}
	settings.GlobalConnectionLimit, settings.PerHostLimit = 64, 64
	m.UpdateSettings(settings)

	const host = "download.example"
	for range 32 {
		if !m.tryConnection(host, "cellular") {
			t.Fatal("cellular could not acquire its full budget")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if m.acquireConnection(ctx, "another.example", "cellular") {
		t.Fatal("cellular exceeded its app-wide budget across hosts")
	}
	for range 32 {
		if !m.tryConnection(host, "wifi") {
			t.Fatal("cellular consumed a Wi-Fi permit")
		}
	}
	if m.tryConnection("another.example", "vpn") {
		t.Fatal("independent budgets bypassed the global limit")
	}
	m.releaseConnection(host, "wifi")
	if !m.tryConnection(host, "wifi") {
		t.Fatal("released Wi-Fi permit was not returned")
	}
}

func TestIndependentBudgetHonorsServerThrottle(t *testing.T) {
	m := NewManager(nil, nil)
	s := m.Settings()
	s.MultiLink, s.CellularConsent = true, true
	s.Links = []string{"kind:wifi", "kind:cellular"}
	s.GlobalConnectionLimit, s.PerHostLimit = 64, 64
	m.UpdateSettings(s)
	const host = "limited.example"
	for range 32 {
		if !m.tryConnection(host, "wifi") {
			t.Fatal("could not fill Wi-Fi budget")
		}
	}
	if !m.tryConnection(host, "cellular") {
		t.Fatal("could not open the 33rd request")
	}
	m.noteServerThrottle(host, &httpError{code: http.StatusServiceUnavailable, retryAfter: "120"})
	m.releaseConnection(host, "cellular")
	if m.tryConnection(host, "cellular") || !m.tryConnection("other.example", "cellular") {
		t.Fatal("shared cap was bypassed or affected a different host")
	}
	m.releaseConnection(host, "wifi")
	if !m.tryConnection(host, "cellular") {
		t.Fatal("fallback did not allow a replacement below the cap")
	}
}

func TestIndependentNetworkWorkers(t *testing.T) {
	const size = 72 << 20
	var active [2]atomic.Int32
	serve := func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		if req.Method == http.MethodHead {
			w.Header().Set("Content-Length", fmt.Sprint(size))
			return
		}
		var start, end int64
		if _, err := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		network := 0
		if req.Header.Get("X-Test-Route") == "cell" {
			network = 1
		}
		active[network].Add(1)
		defer active[network].Add(-1)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte{0})
		w.(http.Flusher).Flush()
		<-req.Context().Done()
	}
	server := httptest.NewServer(http.HandlerFunc(serve))
	defer server.Close()
	m, _, cancel := newTestManager(t)
	defer cancel()
	defer m.Shutdown()
	settings := m.Settings()
	settings.MultiLink, settings.CellularConsent = true, true
	settings.Links = []string{"kind:wifi", "kind:cellular"}
	m.UpdateSettings(settings)
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: server.Client()},
		{ID: "cell", Kind: "cellular", Client: &http.Client{Transport: testRouteTransport("cell")}},
	}})
	job, err := m.Add(AddRequest{URL: server.URL + "/cap.bin", Connections: 32})
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(want int32) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if active[0].Load() == want && active[1].Load() == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("Wi-Fi/cellular workers = %d/%d, want %d/%d", active[0].Load(), active[1].Load(), want, want)
	}
	waitFor(16)
	settings.PerHostLimit, settings.GlobalConnectionLimit = 64, 64
	m.UpdateSettings(settings)
	waitFor(32)
	m.Pause([]string{job.ID})
	waitStatus(t, m, job.ID, StatusPaused, 8*time.Second)
	waitFor(0)
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.connTotal != 0 || len(m.connNetworks) != 0 || len(m.connHosts) != 0 {
		t.Fatal("pause did not release all connection permits")
	}
}

func TestCellularRetryReleasesLeaseForWiFiOnSameHost(t *testing.T) {
	data := []byte("payload available to Wi-Fi")
	payload := &testServer{data: data}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Test-Route") == "cell" {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		time.Sleep(25 * time.Millisecond)
		payload.ServeHTTP(w, req)
	}))
	defer server.Close()
	m := NewManager(nil, nil)
	m.SetDiagnostics(true)
	settings := m.Settings()
	settings.GlobalConnectionLimit, settings.PerHostLimit = 1, 1
	m.UpdateSettings(settings)
	job := &Job{URL: server.URL, Size: int64(len(data))}
	r := newRunner(m, job)
	defer r.cancel()
	r.routes = newRouteSet(r.ctx, []Route{
		{ID: "wifi", Kind: "wifi", Client: &http.Client{Transport: testRouteTransport("wifi")}},
		{ID: "cell", Kind: "cellular", Client: &http.Client{Transport: testRouteTransport("cell")}},
	})
	wifi, cell := r.routes.alive()[0], r.routes.alive()[1]
	dir := t.TempDir()
	file, err := os.Create(filepath.Join(dir, "wifi.bin"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	host := jobHost(job.URL)
	if !m.tryConnection(host, cell.Kind) {
		t.Fatal("could not start cellular request")
	}
	done := make(chan error, 1)
	go func() {
		done <- r.fetchRange(file, job, &Segment{End: job.Size - 1}, cell, host)
	}()
	defer func() {
		cell.cancel()
		<-done
	}()
	deadline := time.Now().Add(2 * time.Second)
	for cell.timeStats.retries.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if cell.timeStats.retries.Load() == 0 || !m.tryConnection(host, wifi.Kind) {
		t.Fatal("cellular backoff held the shared connection permit")
	}
	if err := r.fetchRange(file, job, &Segment{End: job.Size - 1}, wifi, host); err != nil {
		t.Fatal(err)
	}
	checkFile(t, file.Name(), data)
	stats := wifi.timeStats.snapshot()
	if stats.PayloadReceived != job.Size || stats.PayloadWritten != job.Size || stats.FirstByteMS <= 0 {
		t.Fatalf("unexpected Wi-Fi diagnostic sample: %+v", stats)
	}
}

func TestWiFiWritesWhileCellularResponseIsStalled(t *testing.T) {
	const size = 4 << 20
	data := randomData(size)
	payload := &testServer{data: data}
	cellStarted := make(chan struct{})
	releaseCell := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseCell) })
	markCellStarted := sync.OnceFunc(func() { close(cellStarted) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && req.Header.Get("X-Test-Route") == "cell" {
			markCellStarted()
			select {
			case <-releaseCell:
			case <-req.Context().Done():
				return
			}
		}
		payload.ServeHTTP(w, req)
	}))
	defer server.Close()
	defer unblock()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	defer m.Shutdown()
	s := m.Settings()
	s.GlobalConnectionLimit, s.PerHostLimit = 2, 2
	m.UpdateSettings(s)
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: &http.Client{Transport: testRouteTransport("wifi")}},
		{ID: "cell", Kind: "cellular", Client: &http.Client{Transport: testRouteTransport("cell")}},
	}})
	job, err := m.Add(AddRequest{URL: server.URL + "/independent.bin", Connections: 1})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-cellStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("cellular worker never started")
	}
	m.mu.Lock()
	r := m.runners[job.ID]
	m.mu.Unlock()
	if r == nil {
		t.Fatal("download stopped with cellular still blocked")
	}
	deadline := time.Now().Add(3 * time.Second)
	for r.downloaded.Load() < size/2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := r.downloaded.Load(); got < size/2 {
		t.Fatalf("Wi-Fi wrote only %d bytes with cellular blocked", got)
	}
	unblock()
	waitStatus(t, m, job.ID, StatusCompleted, 10*time.Second)
	checkFile(t, filepath.Join(dir, "independent.bin"), data)
}

func TestConnectionLimitWaitsAndReschedules(t *testing.T) {
	m := NewManager(nil, nil)
	s := m.settingsCopy()
	s.GlobalConnectionLimit = 1
	m.UpdateSettings(s)
	if !m.acquireConnection(context.Background(), "a.example", "") {
		t.Fatal("first connection rejected")
	}
	acquired := make(chan bool, 1)
	go func() { acquired <- m.acquireConnection(context.Background(), "b.example", "") }()
	select {
	case <-acquired:
		t.Fatal("second connection did not wait for capacity")
	case <-time.After(50 * time.Millisecond):
	}
	m.releaseConnection("a.example", "")
	select {
	case ok := <-acquired:
		if !ok {
			t.Fatal("waiting connection was not rescheduled")
		}
	case <-time.After(time.Second):
		t.Fatal("waiting connection did not wake after release")
	}
	m.releaseConnection("b.example", "")
}

func TestRoutePickGivesSlowRouteAWorkerFloor(t *testing.T) {
	ctx := context.Background()
	s := newRouteSet(ctx, []Route{
		{ID: "wifi", Kind: "wifi"},
		{ID: "cell", Kind: "cellular"},
	})
	first := s.pick(8)
	if first == nil {
		t.Fatal("expected first route")
	}
	first.conns.Add(1)
	second := s.pick(8)
	if second == nil || second.ID == first.ID {
		t.Fatalf("expected other route to receive initial work: %#v", second)
	}
	second.conns.Add(1)
	third := s.pick(8)
	if third == nil {
		t.Fatal("expected route floor worker")
	}
	third.conns.Add(1)
	fourth := s.pick(8)
	if fourth == nil || fourth.ID != first.ID && fourth.ID != second.ID {
		t.Fatalf("unexpected weighted route: %#v", fourth)
	}
}

type emitFunc func(string, any)

func TestRouteConnectionCounters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/limited" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		time.Sleep(35 * time.Millisecond)
		fmt.Fprint(w, "payload")
	}))
	defer server.Close()
	s := newRouteSet(context.Background(), []Route{{ID: "cell", Client: server.Client()}})
	rt := s.list[0]
	rt.conns.Store(2) // Includes a second worker in backoff.
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	resp, last, finish, err := rt.request(req, false)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	before := s.stats(time.Now(), true)[0]
	if before.Established != 1 || before.Workers != 2 || before.Conns != 0 {
		t.Fatal(before)
	}
	if before.Timing.Requests != 1 || before.Timing.Connections != 1 || before.Timing.HeadersMS <= 0 || before.Timing.Failures != 0 {
		t.Fatalf("unexpected request timing: %+v", before.Timing)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	rt.bytes.Add(int64(len(body)))
	last.Store(time.Now().UnixMilli())
	during := s.stats(time.Now(), true)[0]
	if during.Conns != 1 || during.Bytes != 7 {
		t.Fatal(during)
	}
	if s.stats(time.Now().Add(2*time.Second), true)[0].Conns != 0 {
		t.Fatal("stalled response counted as transferring")
	}
	finish()
	if s.stats(time.Now(), true)[0].Established != 0 {
		t.Fatal("released request still counted")
	}
	limited, _ := http.NewRequest(http.MethodGet, server.URL+"/limited", nil)
	rejected, _, release, err := rt.request(limited, false)
	defer release()
	if err != nil {
		t.Fatal(err)
	}
	defer rejected.Body.Close()
	timing := s.stats(time.Now(), true)[0].Timing
	if timing.Requests != 2 || timing.Failures != 1 || timing.Throttled != 1 {
		t.Fatalf("unexpected throttling counters: %+v", timing)
	}
}

func TestSameClientRecoveryAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rs := []Route{{ID: "wifi", Client: &http.Client{}}, {ID: "cell", Client: &http.Client{}}}
	s := newRouteSet(ctx, rs)
	old := s.list[1]
	s.drop(old)
	s.reconcile(rs)
	if len(s.alive()) != 1 {
		t.Fatal("retry ignored backoff")
	}
	old.retryAt = time.Now()
	s.reconcile(rs)
	if len(s.alive()) != 2 || s.list[1] == old || s.list[1].Client != old.Client {
		t.Fatal("same client did not recover")
	}
	s.drop(s.list[1])
	s.list[1].retryAt = time.Now()
	cancel()
	s.reconcile(rs)
	if !s.list[1].dead.Load() {
		t.Fatal("revived after cancellation")
	}
}

func (f emitFunc) Emit(ev string, data any) { f(ev, data) }

var _ = fmt.Sprint
