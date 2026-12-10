package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func highTestManager(t *testing.T, server *httptest.Server) (*Manager, [2]*Route) {
	t.Helper()
	m := NewManager(nil, nil)
	m.SetPrivateDownloadRoot(t.TempDir())
	s := m.Settings()
	s.MultiLink, s.CellularConsent = true, true
	s.Links = []string{"kind:wifi", "kind:cellular"}
	s.GlobalConnectionLimit, s.PerHostLimit = 64, 64
	m.UpdateSettings(s)
	routes := [2]*Route{}
	for i, kind := range []string{"wifi", "cellular"} {
		transport := server.Client().Transport.(*http.Transport).Clone()
		t.Cleanup(transport.CloseIdleConnections)
		routes[i] = &Route{ID: kind, Kind: kind, Label: kind, Client: &http.Client{Transport: transport, CheckRedirect: SafeRedirect}}
	}
	return m, routes
}

func TestHighPathComparisonMeasuresFourPhasesAndWritesTemporarily(t *testing.T) {
	const sourceBytes = 3 * highComparisonBlock
	chunk := make([]byte, 16<<10)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"diagnostic"`)
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", fmt.Sprint(sourceBytes))
			return
		}
		var from, to int64
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &from, &to); err != nil || from < 0 || to >= 2*highComparisonBlock {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		left := to - from + 1
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, sourceBytes))
		w.Header().Set("Content-Length", fmt.Sprint(left))
		w.WriteHeader(http.StatusPartialContent)
		w.(http.Flusher).Flush()
		for left > 0 && sleepCtx(r.Context(), 25*time.Millisecond) {
			n, err := w.Write(chunk[:min(left, int64(len(chunk)))])
			if err != nil {
				return
			}
			left -= int64(n)
		}
	}))
	defer server.Close()
	m, routes := highTestManager(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	var live []ComparisonProgress
	report := m.compareHigh(ctx, routes, server.URL, time.Second, func(p ComparisonProgress) {
		live = append(live, p)
	})
	if report.Stopped != "" || len(report.Phases) != 4 {
		t.Fatalf("four-phase comparison incomplete: %q, %d phases", report.Stopped, len(report.Phases))
	}
	for i, phase := range report.Phases {
		if phase.Outcome != "measured" || phase.Seconds < 1 || phase.CombinedBytesPerSecond <= 0 {
			t.Fatalf("invalid sample for %s: %+v", phase.Name, phase)
		}
		if len(phase.Paths) != min(i/2+1, 2) {
			t.Fatalf("unexpected path count for %s: %d", phase.Name, len(phase.Paths))
		}
		for _, path := range phase.Paths {
			if path.Established != 32 || path.Observed.MinEstablished != 32 || path.Transferring == 0 ||
				path.MeasuredBytes <= 0 || path.MeasuredBytes >= path.Bytes || path.Bytes > highComparisonBlock {
				t.Fatalf("invalid path sample %+v for %s", path, phase.Name)
			}
			if (i == 3) != (path.Observed.WrittenBytes > 0) {
				t.Fatalf("unexpected file write count for %s: %d", phase.Name, path.Observed.WrittenBytes)
			}
		}
	}
	if !strings.Contains(report.EndpointNote, "matched across phases") {
		t.Fatal(report.EndpointNote)
	}
	var measured [4]bool
	for _, update := range live {
		if update.Stage == "measuring" && update.PhaseIndex >= 1 && update.PhaseIndex <= len(measured) &&
			update.PhaseCount == 4 && len(update.Paths) > 0 &&
			update.Paths[0].Established == 32 && update.Paths[0].PayloadBytes > 0 {
			measured[update.PhaseIndex-1] = true
		}
	}
	for i, logged := range measured {
		if !logged {
			t.Errorf("phase %d did not publish actual measurement progress", i+1)
		}
	}
	files, err := os.ReadDir(m.privateRoot)
	if err != nil || len(files) != 0 || m.connTotal != 0 || len(m.jobs) != 0 {
		t.Fatalf("diagnostic left files, leases or jobs: %v, files=%d, leases=%d, jobs=%d", err, len(files), m.connTotal, len(m.jobs))
	}
}

func TestHighPathComparisonStopsAfterThrottle(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", fmt.Sprint(2*highComparisonBlock))
			return
		}
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	m, routes := highTestManager(t, server)
	report := m.compareHigh(context.Background(), routes, server.URL, time.Second, nil)
	if len(report.Phases) != 1 || report.Phases[0].Outcome != "inconclusive" ||
		report.RetryAt == nil || time.Until(*report.RetryAt) < 9*time.Minute || m.connTotal != 0 {
		t.Fatalf("expected immediate throttle stop and no later phases: %+v", report)
	}
}

func TestHighComparisonBudgetBoundsConcurrentPayload(t *testing.T) {
	meter := newHighMeter(highSource{}, func(string) {})
	meter.remaining.Store(104)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			body := meter.openBody(io.NopCloser(bytes.NewReader(make([]byte, 64))))
			defer body.Close()
			_, _ = io.Copy(io.Discard, body)
		})
	}
	workers.Wait()
	if got := meter.received.Load(); got != 104 {
		t.Fatalf("budget allowed %d payload bytes, want 104", got)
	}
}

func TestDiagnosticRunnerCannotRefreshToUnmeteredClients(t *testing.T) {
	m := NewManager(nil, nil)
	ctx := context.Background()
	route := Route{ID: "wifi", Client: &http.Client{}}
	r := newRunner(m, &Job{})
	defer r.cancel()
	r.routes = newRouteSet(ctx, []Route{route})
	r.fixedRoutes = true
	m.SetRouter(fakeRouter{routes: []Route{{ID: "wifi", Client: http.DefaultClient}}})
	r.refreshRoutes(&Job{})
	if current := r.routes.alive(); len(current) != 1 || current[0].Client != route.Client {
		t.Fatal("diagnostic runner replaced a metered HTTP client")
	}
}
