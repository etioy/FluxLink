package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/StrStark/advance-download-manager/internal/core"
	"github.com/StrStark/advance-download-manager/internal/service"
)

func newTestServer(t *testing.T, cfg Config) *httptest.Server {
	t.Helper()
	hub := NewHub()
	m := core.NewManager(core.NewStore(filepath.Join(t.TempDir(), "state.json")), hub)
	svc := service.New(m)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := svc.Attach(ctx, hub.Emit); err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{
		"index.html":         {Data: []byte("<title>FluxLink</title>")},
		"assets/app.js":      {Data: []byte("export {}")},
		"assets/app.css":     {Data: []byte("body {}")},
		"assets/icon.png":    {Data: []byte("icon fixture")},
		"private-state.json": {Data: []byte("{}")},
	}
	srv := httptest.NewServer(Handler(cfg, svc, hub, assets))
	t.Cleanup(srv.Close)
	return srv
}

func TestWebViewBootstrap(t *testing.T) {
	srv := newTestServer(t, Config{Token: "secret"})
	client := srv.Client()
	check := func(method, path, bearer string, status int, content string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader("[]"))
		if err != nil {
			t.Fatal(err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status || !strings.Contains(string(body), content) {
			t.Fatalf("%s %s: status %d, body %q, error %v", method, path, res.StatusCode, body, err)
		}
		if res.Header.Get("Set-Cookie") != "" {
			t.Fatalf("%s set an unexpected cookie", path)
		}
		if strings.HasPrefix(path, "/api/") && res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s allows storage of API responses", path)
		}
	}
	check("GET", "/#token=secret", "", 200, "<title>FluxLink</title>")
	check("GET", "/assets/app.js", "", 200, "export {}")
	check("GET", "/assets/app.css", "", 200, "body {}")
	check("GET", "/assets/icon.png", "", 200, "icon fixture")
	check("GET", "/assets/", "", 404, "")
	check("GET", "/private-state.json", "", 404, "")
	check("GET", "/api/ping", "secret", 200, `"kind":"android"`)
	check("POST", "/api/call/GetState", "secret", 200, `"result":`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("SSE: status %d, content type %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("SSE responses must not be stored")
	}
}

func TestBearerAuth(t *testing.T) {
	srv := newTestServer(t, Config{Token: "s3cret"})
	c := &http.Client{}

	if r, _ := c.Get(srv.URL + "/api/ping"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: got %d", r.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/ping?token=s3cret", nil)
	if r, _ := c.Do(req); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("query token: got %d", r.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/api/ping", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	r, err := c.Do(req)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("bearer: %v %d", err, r.StatusCode)
	}
}

func TestPrivateAPIRejectsMissingAndInvalidCredentials(t *testing.T) {
	srv := newTestServer(t, Config{Token: "secret"})
	for _, endpoint := range []struct{ method, path string }{
		{"GET", "/api/ping"},
		{"GET", "/api/events"},
		{"POST", "/api/call/NetworkStatus"},
		{"POST", "/api/call/GetState"},
		{"POST", "/api/call/AddDownload"},
		{"GET", "/api/unknown"},
	} {
		for _, bearer := range []string{"", "Bearer wrong"} {
			req, err := http.NewRequest(endpoint.method, srv.URL+endpoint.path+"?token=secret", strings.NewReader("[]"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", bearer)
			req.AddCookie(&http.Cookie{Name: "token", Value: "secret"})
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s %s with %q: got %d, want 401", endpoint.method, endpoint.path, bearer, res.StatusCode)
			}
		}
	}
}

func TestEmptyTokenFailsClosed(t *testing.T) {
	srv := newTestServer(t, Config{})
	r, err := http.Get(srv.URL + "/api/ping")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("empty token: got %d, want %d", r.StatusCode, http.StatusUnauthorized)
	}
}

func TestPingAndPendingURLs(t *testing.T) {
	pending := []string{"https://example.com/a.zip"}
	srv := newTestServer(t, Config{Token: "s3cret", PendingURLs: func() []string { p := pending; pending = nil; return p }})
	c := &http.Client{}
	call := func(m string) string {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/call/"+m, strings.NewReader("[]"))
		req.Header.Set("Authorization", "Bearer s3cret")
		req.Header.Set("Content-Type", "application/json")
		r, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var b strings.Builder
		buf := make([]byte, 512)
		n, _ := r.Body.Read(buf)
		b.Write(buf[:n])
		return strings.TrimSpace(b.String())
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/ping", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	r, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(body)); got != `{"kind":"android"}` {
		t.Fatalf("ping: %s", got)
	}
	if got := call("PendingURLs"); got != `{"result":["https://example.com/a.zip"]}` {
		t.Fatalf("PendingURLs: %s", got)
	}
	if got := call("PendingURLs"); got != `{"result":[]}` {
		t.Fatalf("PendingURLs second call: %s", got)
	}
}
