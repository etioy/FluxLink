package core

import (
	"context"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateStagingDownloadWithHTTPConsent(t *testing.T) {
	dir := t.TempDir()
	staging := filepath.Join(dir, "staging")
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	m := NewManager(NewStore(filepath.Join(dir, "state.json")), &recEmitter{})
	m.SetPrivateDownloadRoot(staging)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	data := randomData(2 << 20)
	server := httptest.NewServer(&testServer{data: data})
	defer server.Close()
	req := AddRequest{URL: server.URL + "/file.bin", Dir: filepath.Join(dir, "other"), Paused: true}
	if _, err := m.Add(req); err == nil {
		t.Fatal("private staging accepted HTTP without confirmation")
	}
	req.AllowHTTP = true
	job, err := m.Add(req)
	if err != nil {
		t.Fatal(err)
	}
	jobDir := filepath.Join(staging, job.ID)
	if job.Dir != jobDir {
		t.Fatalf("expected per-job staging, got %q", job.Dir)
	}
	if err := os.Mkdir(jobDir, 0o700); err != nil {
		t.Fatal(err)
	}
	existing := []byte("existing")
	if err := os.WriteFile(filepath.Join(jobDir, "file.bin"), existing, 0o600); err != nil {
		t.Fatal(err)
	}
	m.Resume([]string{job.ID})
	done := waitStatus(t, m, job.ID, StatusCompleted, 10*time.Second)
	if done.Filename != "file (1).bin" {
		t.Fatalf("unexpected finalized filename: %s", done.Filename)
	}
	checkFile(t, done.Path(), data)
	checkFile(t, filepath.Join(jobDir, "file.bin"), existing)
}

func TestPartialReservationAndNoClobberFinalization(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	job := &Job{Filename: "download.bin"}
	f, err := openPartial(root, job, false, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("downloaded")
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("writing partial: %v, closing partial: %v", err, closeErr)
	}
	if duplicate, err := openPartial(root, job, false, true); !errors.Is(err, fs.ErrExist) {
		if duplicate != nil {
			duplicate.Close()
		}
		t.Fatalf("unexpected result reserving duplicate partial: %v", err)
	}
	if err := root.WriteFile(job.Filename, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	part := job.Filename + ".part"
	if err := moveCompleted(root, part, job.Filename); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("unexpected result finalizing to existing name: %v", err)
	}
	if data, err := root.ReadFile(job.Filename); err != nil || string(data) != "existing" {
		t.Fatalf("existing destination changed: %q, %v", data, err)
	}
	if err := moveCompleted(root, part, "download (1).bin"); err != nil {
		t.Fatal(err)
	}
	if data, err := root.ReadFile("download (1).bin"); err != nil || string(data) != "downloaded" {
		t.Fatalf("incorrect completed file: %q, %v", data, err)
	}
}
