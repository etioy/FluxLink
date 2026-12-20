package core

import (
	"sync"
	"testing"
)

func TestResolvedTargetMatchesQueuedName(t *testing.T) {
	m, _, cancel := newTestManager(t)
	defer cancel()
	for _, req := range []AddRequest{
		{URL: "https://example.org/report%20one.pdf?sig=a%2Bb"},
		{URL: "https://www.dropbox.com/s/id/name.zip?dl=0", Filename: "..\\path?a.zip"},
		{URL: "https://example.org/x", Filename: "CON"},
	} {
		req.Paused = true
		req.Headers = map[string]string{"Authorization": "private"}
		req.DestinationProof = "folder:replacement"
		want := ResolveTargets([]AddRequest{req})[0]
		j, err := m.Add(req)
		if err != nil {
			t.Fatal(err)
		}
		if want.Filename != j.Filename || want.URL != j.URL || want.Headers != nil {
			t.Fatal("target mismatch or leaked credentials")
		}
		if j.DestinationProof != req.DestinationProof || j.PublicView().DestinationProof != "" {
			t.Fatal("replacement binding lost or exposed")
		}
	}
}

func TestConcurrentCheckedSubmissions(t *testing.T) {
	m, _, cancel := newTestManager(t)
	defer cancel()
	req := AddRequest{URL: "https://example.org/file.zip", Paused: true, DestinationProof: "folder"}
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func() { defer group.Done(); m.Add(req) }()
	}
	group.Wait()
	if len(m.Snapshot().Jobs) != 1 {
		t.Fatal("duplicate accepted")
	}
	req.Filename = "file (1).zip"
	if _, err := m.Add(req); err != nil {
		t.Fatal(err)
	}
}
