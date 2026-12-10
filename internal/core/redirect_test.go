package core

import (
	"net/http"
	"net/url"
	"testing"
)

func TestSafeRedirectStripsCredentialsAcrossOrigins(t *testing.T) {
	from, _ := url.Parse("https://source.example/file")
	to, _ := url.Parse("https://cdn.example/file")
	previous := &http.Request{URL: from, Header: make(http.Header)}
	previous.Header.Set("Authorization", "Bearer secret")
	req := &http.Request{URL: to, Header: http.Header{"Authorization": {"Bearer secret"}, "Cookie": {"sid=x"}}}
	req.Header.Set("X-Api-Key", "sentinel")
	req.Header.Set("Range", "bytes=0-9")
	if err := SafeRedirect(req, []*http.Request{previous}); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" || req.Header.Get("X-Api-Key") != "" {
		t.Fatal("credential headers crossed an origin")
	}
	if req.Header.Get("Range") != "bytes=0-9" {
		t.Fatal("range must survive the redirect")
	}
	back := &http.Request{URL: from, Header: http.Header{"X-Api-Key": {"sentinel"}}}
	if err := SafeRedirect(back, []*http.Request{previous, {URL: to}}); err != nil || back.Header.Get("X-Api-Key") != "" {
		t.Fatal("credential restored after a cross-origin hop")
	}
}

func TestDownloadHTTPAuthorizationAndScopedHeaders(t *testing.T) {
	if validateDownloadURL("http://example.test/file", nil, false) == nil {
		t.Fatal("HTTP requires consent")
	}
	if err := validateDownloadURL("http://example.test/file", nil, true); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"X-Api-Key": "sentinel"}
	if validateDownloadURL("http://example.test/file", headers, true) == nil {
		t.Fatal("HTTP accepted credentials")
	}
	if validateDownloadURL("https://user:pass@example.test/file", nil, true) == nil {
		t.Fatal("URL accepted userinfo")
	}
	req, _ := http.NewRequest("GET", "https://cdn.test/final", nil)
	applyHeadersForURL(req, headers, "https://example.test/file")
	if req.Header.Get("X-Api-Key") != "" {
		t.Fatal("range would reattach credentials on a new host")
	}
	applyHeadersForURL(req, headers, "https://cdn.test/file")
	if req.Header.Get("X-Api-Key") != "sentinel" {
		t.Fatal("same-origin credentials lost")
	}
	if len((Job{Headers: headers}).PublicView().Headers) != 0 {
		t.Fatal("job view exposed headers")
	}
}

func TestSafeRedirectRejectsHTTPSDowngrade(t *testing.T) {
	from, _ := url.Parse("https://source.example/file")
	to, _ := url.Parse("http://source.example/file")
	if err := SafeRedirect(&http.Request{URL: to}, []*http.Request{{URL: from}}); err != ErrHTTPSDowngrade {
		t.Fatalf("expected HTTPS downgrade rejection, got %v", err)
	}
}
