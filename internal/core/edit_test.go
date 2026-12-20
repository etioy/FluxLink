package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func editFor(j Job) EditRequest {
	return EditRequest{ID: j.ID, PreviousName: j.Filename, PreviousURL: j.URL, PreviousBytes: j.Downloaded, Filename: "renamed.bin", URL: j.URL, DestinationProof: "checked"}
}

func TestPausedEditIntegrity(t *testing.T) {
	data := randomData(3 << 20)
	original := &testServer{data: data}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/new" {
			http.Redirect(w, r, "/same", 302)
			return
		}
		original.ServeHTTP(w, r)
	}))
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	client := srv.Client()
	client.CheckRedirect = SafeRedirect
	m.SetRouter(fakeRouter{routes: []Route{{ID: "wifi", Client: client}}})
	j, err := m.Add(AddRequest{URL: srv.URL + "/same", Paused: true, Filename: "original.bin"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const n = 65536
	if err = os.WriteFile(j.PartPath(), data[:n], 0600); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	current := m.jobs[j.ID]
	current.Downloaded = n
	current.Segments = []Segment{{Start: 0, Done: n, End: int64(len(data)) - 1}}
	current.Size = int64(len(data))
	current.Probed = true
	current.Resumable = true
	current.FinalURL = j.URL
	current.ETag = "\"v1\""
	m.mu.Unlock()
	j, _ = m.Job(j.ID)
	req := editFor(j)
	req.URL = srv.URL + "/different"
	reply, err := m.EditPaused(context.Background(), req)
	if err != nil || !reply.RestartRequired {
		t.Fatal("unverified source accepted", err)
	}
	unchanged, _ := m.Job(j.ID)
	if unchanged.URL != j.URL || unchanged.Downloaded != n {
		t.Fatal("unconfirmed reset")
	}
	checkFile(t, j.PartPath(), data[:n])
	req.URL = srv.URL + "/new"
	reply, err = m.EditPaused(context.Background(), req)
	if err != nil || reply.Job == nil || reply.Job.Downloaded != n || reply.Job.Status != StatusPaused {
		t.Fatal("compatible edit failed", err)
	}
	saved, err := m.store.Load()
	if err != nil || saved.Jobs[0].PartPath() != j.PartPath() || saved.Jobs[0].Filename != req.Filename {
		t.Fatal("checkpoint mismatch", err)
	}
	checkFile(t, j.PartPath(), data[:n])
	m.Resume([]string{j.ID})
	waitStatus(t, m, j.ID, StatusCompleted, 15*time.Second)
	checkFile(t, filepath.Join(dir, req.Filename), data)
	if _, err := os.Stat(j.PartPath()); !os.IsNotExist(err) {
		t.Fatal("orphan partial file")
	}
}

func TestEditGuards(t *testing.T) {
	m := NewManager(nil, &recEmitter{})
	j := &Job{ID: "a", URL: "https://example.org/a", Filename: "a.bin", Headers: map[string]string{"Authorization": "secret"}}
	m.jobs[j.ID] = j
	req := editFor(*j)
	for _, status := range []Status{StatusQueued, StatusProbing, StatusDownloading, StatusCompleted, StatusFailed} {
		j.Status = status
		if _, err := m.EditPaused(context.Background(), req); err == nil {
			t.Fatal(status)
		}
	}
	j.Status = StatusPaused
	for _, bad := range []string{"http://example.org/b", "https://another.example/b", "file:///example", "https://user:pw@example.org/f"} {
		req.URL = bad
		if _, err := m.EditPaused(context.Background(), req); err == nil {
			t.Fatal("unsafe URL accepted")
		}
	}
	req = editFor(*j)
	req.Filename = "../x.bin"
	if _, err := m.EditPaused(context.Background(), req); err == nil {
		t.Fatal("invalid name accepted")
	}
	req.Filename = "b.bin"
	m.jobs["b"] = &Job{Filename: "B.bin", Status: StatusQueued}
	if _, err := m.EditPaused(context.Background(), req); err == nil {
		t.Fatal("conflict accepted")
	}
	delete(m.jobs, "b")
	req.URL = j.URL
	r, err := m.EditPaused(context.Background(), req)
	if err != nil || r.Job == nil || r.Job.Headers != nil || j.Headers["Authorization"] != "secret" {
		t.Fatal("unsafe credential handling", err)
	}
}

func TestConfirmedEditRestartsOnlyOnResume(t *testing.T) {
	data := randomData(1 << 20)
	srv := httptest.NewServer(&testServer{data: data})
	defer srv.Close()
	m, dir, cancel := newTestManager(t)
	defer cancel()
	j, err := m.Add(AddRequest{URL: srv.URL + "/old", Paused: true, Filename: "old.bin", AllowHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(dir, 0700)
	if err = os.WriteFile(j.PartPath(), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.jobs[j.ID].Probed = true
	m.jobs[j.ID].Downloaded = 3
	m.mu.Unlock()
	j, _ = m.Job(j.ID)
	req := editFor(j)
	req.Restart = true
	req.AllowHTTP = true
	req.URL = srv.URL + "/next"
	r, err := m.EditPaused(context.Background(), req)
	if err != nil || r.Job == nil || r.Job.Downloaded != 0 || r.Job.Status != StatusPaused {
		t.Fatal(err)
	}
	checkFile(t, j.PartPath(), []byte("old"))
	m.Resume([]string{j.ID})
	waitStatus(t, m, j.ID, StatusCompleted, 10*time.Second)
	checkFile(t, filepath.Join(dir, req.Filename), data)
}
