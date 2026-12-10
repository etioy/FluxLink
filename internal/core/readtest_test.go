package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadTestUsesSelectedRouteWithoutChangingJob(t *testing.T) {
	data := []byte("example file")
	var requests atomic.Int32
	payload := &testServer{data: data}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		if req.Header.Get("Range") != "bytes=0-11" || req.Header.Get("X-Test-Auth") != "origin-only" {
			t.Error("read test did not reuse the job headers and bounded range")
		}
		payload.ServeHTTP(w, req)
	}))
	defer server.Close()
	m := NewManager(nil, nil)
	m.SetRouter(fakeRouter{routes: []Route{{ID: "wifi", Kind: "wifi", Client: server.Client()}}})
	settings := m.Settings()
	settings.Links, settings.MultiLink = []string{"kind:wifi"}, true
	m.UpdateSettings(settings)
	job, err := m.Add(AddRequest{
		URL: server.URL, Size: int64(len(data)), Paused: true,
		Headers: map[string]string{"X-Test-Auth": "origin-only"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadTest(context.Background(), job.ID); err == nil || requests.Load() != 0 {
		t.Fatal("read test connected without an explicit single network")
	}
	settings.MultiLink = false
	m.UpdateSettings(settings)
	result, err := m.ReadTest(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Bytes != int64(len(data)) || result.Kind != "wifi" ||
		result.Status != http.StatusPartialContent || requests.Load() != 1 {
		t.Fatalf("unexpected read test result: %+v", result)
	}
	saved, ok := m.Job(job.ID)
	if !ok || saved.Status != StatusPaused || saved.Downloaded != 0 {
		t.Fatal("read test changed download state")
	}
}

func TestReadTestAndNormalDownloadOnSameRoute(t *testing.T) {
	const size = 1 << 20
	data := randomData(size)
	// Pace the server to approximately 250 KiB/s per connection.
	payload := &testServer{data: data, delayPerKB: 4 * time.Millisecond}
	gets := make(chan time.Time, 2)
	var requestCount atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			if req.Header.Get("Range") != "bytes=0-1048575" {
				t.Error("the read test and download must request the same bytes")
			}
			if int(requestCount.Add(1)) <= cap(gets) {
				gets <- time.Now()
			}
		}
		payload.ServeHTTP(w, req)
	}))
	defer server.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	defer m.Shutdown()
	m.SetRouter(fakeRouter{routes: []Route{
		{ID: "wifi", Kind: "wifi", Client: server.Client()},
	}})
	settings := m.Settings()
	settings.Links, settings.MultiLink = []string{"kind:wifi"}, false
	m.UpdateSettings(settings)
	job, err := m.Add(AddRequest{URL: server.URL + "/sample.bin", Connections: 1, Size: size, Paused: true})
	if err != nil {
		t.Fatal(err)
	}
	sample, err := m.ReadTest(context.Background(), job.ID)
	if err != nil || sample.Bytes != size || sample.Status != http.StatusPartialContent {
		t.Fatalf("expected a complete read sample: %+v, %v", sample, err)
	}
	select {
	case <-gets:
	default:
		t.Fatal("read-only sample request was not observed")
	}
	m.Resume([]string{job.ID})
	waitStatus(t, m, job.ID, StatusCompleted, 15*time.Second)
	select {
	case start := <-gets:
		t.Logf("Read-only sample: %.0f KiB/s. Normal download: %.0f KiB/s",
			float64(size)/1024/sample.Seconds, float64(size)/1024/time.Since(start).Seconds())
	default:
		t.Fatal("normal download request was not observed")
	}
	if got := requestCount.Load(); got != 2 {
		t.Fatalf("expected one GET per path, got %d", got)
	}
	checkFile(t, filepath.Join(dir, "sample.bin"), data)
}
