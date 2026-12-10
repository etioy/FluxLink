package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPathComparisonUsesAuthorizedClientsAndRedactsURLs(t *testing.T) {
	body := make([]byte, comparisonRange)
	var requests [2]atomic.Int32
	for i := range body {
		body[i] = byte(i)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Error("comparison forwarded credentials")
		}
		path := 0
		if req.Header.Get("X-Test-Path") == "cellular" {
			path = 1
		}
		requests[path].Add(1)
		var from, to int
		if _, err := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &from, &to); err != nil ||
			from < path*comparisonBlock || to >= (path+1)*comparisonBlock || to-from+1 != comparisonRange {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, 2*comparisonBlock))
		w.Header().Set("Content-Length", fmt.Sprint(comparisonRange))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(body)
	}))
	defer server.Close()
	makeRoute := func(kind string) Route {
		tr := server.Client().Transport.(*http.Transport).Clone()
		tr.TLSClientConfig.ServerName = "example.com"
		tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}
		t.Cleanup(tr.CloseIdleConnections)
		return Route{ID: kind, Kind: kind, Client: &http.Client{Transport: &comparisonTestTransport{tr, kind}, CheckRedirect: SafeRedirect}}
	}
	m := NewManager(nil, nil)
	settings := m.Settings()
	settings.MultiLink, settings.CellularConsent = true, true
	settings.Links = []string{"kind:wifi", "kind:cellular"}
	m.UpdateSettings(settings)
	m.SetRouter(fakeRouter{routes: []Route{makeRoute("wifi"), makeRoute("cellular")}})
	req := PathComparisonRequest{
		Primary: "https://a.example/private-path?token=secret-token", Secondary: "https://b.example/other",
	}
	if _, err := m.ComparePaths(context.Background(), req, nil); err == nil ||
		requests[0].Load()+requests[1].Load() != 0 {
		t.Fatal("comparison began without consent")
	}
	req.Consent = true
	holds := []bool{}
	result, err := m.ComparePaths(context.Background(), req, func(held bool) { holds = append(holds, held) })
	if err != nil || result.Stopped != "" || len(result.Phases) != 8 {
		t.Fatalf("comparison incomplete: %v, %q, %d phases", err, result.Stopped, len(result.Phases))
	}
	if len(holds) != 2 || !holds[0] || holds[1] {
		t.Fatalf("incorrect native network hold: %v", holds)
	}
	for _, phase := range result.Phases {
		if phase.Seconds <= 0 {
			t.Fatalf("%s failed to start: %+v", phase.Name, phase)
		}
		if phase.Outcome != "inconclusive" {
			t.Fatalf("%s exhausted a range before the sustained window: %+v", phase.Name, phase)
		}
		for _, route := range phase.Paths {
			if route.Established != comparisonStreams || route.Bytes <= 0 || route.Bytes > comparisonBlock {
				t.Fatalf("%s invalid path sample: %+v", phase.Name, route)
			}
		}
	}
	if requests[0].Load() != 6*comparisonStreams || requests[1].Load() != 6*comparisonStreams {
		t.Fatalf("unexpected request count: Wi-Fi %d, mobile %d", requests[0].Load(), requests[1].Load())
	}
	raw, err := json.Marshal(result)
	if err != nil || bytes.Contains(raw, []byte("secret-token")) || strings.Contains(string(raw), "private-path") {
		t.Fatal("report exposed the input URL")
	}
	if m.connTotal != 0 || m.readTestRunning {
		t.Fatal("comparison did not release its resource reservations")
	}
}

func TestPathComparisonSkipsThrottledOrigin(t *testing.T) {
	m := NewManager(nil, nil)
	var calls atomic.Int32
	route := Route{ID: "wifi", Kind: "wifi", Client: &http.Client{Transport: comparisonThrottleTransport{&calls}}}
	routes := [2]*Route{&route}
	sources := [2]string{"https://source.example/file", "https://independent.example/file"}
	assignment := [2]int{0, -1}
	phase := m.comparePhase(context.Background(), "first request", routes, sources, assignment, nil)
	if phase.Outcome != "inconclusive" || phase.RetryAt == nil || time.Until(*phase.RetryAt) < 9*time.Minute {
		t.Fatalf("Retry-After was not respected: %+v", phase)
	}
	firstCalls := calls.Load()
	skipped := m.comparePhase(context.Background(), "later request", routes, sources, assignment, nil)
	if firstCalls == 0 || calls.Load() != firstCalls || skipped.Outcome != "inconclusive" ||
		skipped.RetryAt == nil || skipped.EndReason != "skipped during provider cooldown" {
		t.Fatalf("provider was retried during cooldown: %+v", skipped)
	}
}

type comparisonThrottleTransport struct{ calls *atomic.Int32 }

func (p comparisonThrottleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p.calls.Add(1)
	return &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": {"600"}},
		Body:       http.NoBody,
		Request:    req,
	}, nil
}

func TestPathComparisonCancellationReleasesRadioAndPermits(t *testing.T) {
	m := NewManager(nil, nil)
	settings := m.Settings()
	settings.MultiLink, settings.CellularConsent = true, true
	settings.Links = []string{"kind:wifi", "kind:cellular"}
	m.UpdateSettings(settings)
	started := make(chan struct{}, comparisonStreams)
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: &http.Client{Transport: waitingComparisonTransport{started}}},
		{ID: "cellular", Kind: "cellular", Client: &http.Client{Transport: waitingComparisonTransport{started}}},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() {
		select {
		case <-started:
			p := m.PathComparisonProgress("cancel-test")
			if p == nil || p.Stage != "setup" || p.PhaseIndex != 1 || m.PathComparisonProgress("another-run") != nil {
				t.Error("comparison status was missing or visible for the wrong run")
			}
			m.CancelPathComparison()
		case <-ctx.Done():
		}
	}()
	var held bool
	result, err := m.ComparePaths(ctx, PathComparisonRequest{
		Primary: "https://a.example/file", Secondary: "https://b.example/file", Consent: true, RunID: "cancel-test",
	}, func(value bool) { held = value })
	if err != nil || held || m.connTotal != 0 || result.Stopped == "" {
		t.Fatalf("cancelled comparison did not clean up: %v, held=%t, leases=%d, stopped=%q",
			err, held, m.connTotal, result.Stopped)
	}
	if m.PathComparisonProgress("cancel-test") != nil {
		t.Fatal("comparison left stale live status after cancellation")
	}
}

type waitingComparisonTransport struct{ started chan<- struct{} }

func (p waitingComparisonTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p.started <- struct{}{}
	<-req.Context().Done()
	return nil, req.Context().Err()
}

type comparisonTestTransport struct {
	base *http.Transport
	kind string
}

func TestComparisonSelectsOneRoutePerNetworkAndKeepsTheSnapshot(t *testing.T) {
	wifi := Route{ID: "wifi", Kind: "wifi", Client: &http.Client{}, Generation: 1}
	cell := Route{ID: "mobile", Kind: "cellular", Client: &http.Client{}, Generation: 2}
	secondCell := Route{ID: "second-mobile", Kind: "cellular", Client: &http.Client{}}
	pinned := chooseComparisonRoutes([]Route{wifi, cell, secondCell}, [2]*Route{})
	if pinned[0] == nil || pinned[1] == nil || pinned[0].ID != wifi.ID || pinned[1].ID != cell.ID {
		t.Fatalf("extra eligible routes prevented comparison startup: %+v", pinned)
	}
	pair := chooseComparisonRoutes([]Route{secondCell, cell, wifi}, pinned)
	if pair[0] == nil || pair[1] == nil || pair[1].ID != cell.ID {
		t.Fatal("reordered routes displaced a pinned connection")
	}
	cell.Generation++
	pair = chooseComparisonRoutes([]Route{secondCell, cell, wifi}, pinned)
	if pair[0] == nil || pair[1] != nil {
		t.Fatal("a changed generation silently replaced a pinned connection")
	}
}

func (p *comparisonTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("X-Test-Path", p.kind)
	return p.base.RoundTrip(req)
}
