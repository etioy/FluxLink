package core

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/StrStark/advance-download-manager/internal/nettransport"
)

func TestResponsePeerOmitsPrivateAddressAndRequestSecrets(t *testing.T) {
	server := httptest.NewTLSServer(&testServer{data: []byte("sample")})
	defer server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL+"/private-name?token=secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	rt := &routeState{Route: Route{Client: server.Client()}}
	resp, _, finish, err := rt.request(req, false)
	defer finish()
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	want := ResponsePeer{Peer: "local", Family: "IPv4", Protocol: "HTTP/1.1", Status: http.StatusOK}
	if got := rt.lastResponse.Load(); got == nil || *got != want {
		t.Fatalf("unexpected response metadata: %+v", got)
	}
}

// Measure complete downloads with the production direct transport and an
// unpaced TLS origin. Timing includes probing, scheduling and finalization.
func TestUnpacedTLSDownload(t *testing.T) {
	data := randomData(32 << 20)
	server := httptest.NewTLSServer(&testServer{data: data})
	defer server.Close()
	for _, workers := range []int{1, 16} {
		t.Run(fmt.Sprintf("%d-workers", workers), func(t *testing.T) {
			transport := nettransport.NewDirect(nil)
			transport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
			defer transport.CloseIdleConnections()
			m, dir, cancel := newTestManager(t)
			defer cancel()
			defer m.Shutdown()
			client := &http.Client{Transport: transport, CheckRedirect: SafeRedirect}
			m.SetRouter(fakeRouter{routes: []Route{{ID: "wifi", Kind: "wifi", Client: client}}})
			start := time.Now()
			job, err := m.Add(AddRequest{URL: server.URL + "/sample.bin", Connections: workers})
			if err != nil {
				t.Fatal(err)
			}
			waitStatus(t, m, job.ID, StatusCompleted, 30*time.Second)
			t.Logf("complete download %.1f MiB/s", float64(len(data))/(1<<20)/time.Since(start).Seconds())
			checkFile(t, filepath.Join(dir, "sample.bin"), data)
		})
	}
}
