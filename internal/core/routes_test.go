package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	if !m.acquireConnection(ctx, "a.example") {
		t.Fatal("first connection rejected")
	}
	if m.acquireConnection(blocked, "a.example") {
		t.Fatal("per-host limit not enforced")
	}
	if !m.acquireConnection(ctx, "b.example") {
		t.Fatal("global limit rejected second host")
	}
	if m.acquireConnection(blocked, "c.example") {
		t.Fatal("global limit not enforced")
	}
	m.releaseConnection("a.example")
	m.releaseConnection("b.example")
}

func TestConnectionLimitWaitsAndReschedules(t *testing.T) {
	m := NewManager(nil, nil)
	s := m.settingsCopy()
	s.GlobalConnectionLimit = 1
	m.UpdateSettings(s)
	if !m.acquireConnection(context.Background(), "a.example") {
		t.Fatal("first connection rejected")
	}
	acquired := make(chan bool, 1)
	go func() { acquired <- m.acquireConnection(context.Background(), "b.example") }()
	select {
	case <-acquired:
		t.Fatal("second connection did not wait for capacity")
	case <-time.After(50 * time.Millisecond):
	}
	m.releaseConnection("a.example")
	select {
	case ok := <-acquired:
		if !ok {
			t.Fatal("waiting connection was not rescheduled")
		}
	case <-time.After(time.Second):
		t.Fatal("waiting connection did not wake after release")
	}
	m.releaseConnection("b.example")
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "payload") }))
	defer server.Close()
	s := newRouteSet(context.Background(), []Route{{ID: "cell", Client: server.Client()}})
	rt := s.list[0]
	rt.conns.Store(2) // Includes a second worker in backoff.
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	resp, last, finish, err := rt.request(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	before := s.stats(time.Now(), true)[0]
	if before.Established != 1 || before.Workers != 2 || before.Conns != 0 {
		t.Fatal(before)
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
