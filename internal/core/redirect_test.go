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
	if err := SafeRedirect(req, []*http.Request{previous}); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
		t.Fatal("credential headers crossed an origin")
	}
}

func TestSafeRedirectRejectsHTTPSDowngrade(t *testing.T) {
	from, _ := url.Parse("https://source.example/file")
	to, _ := url.Parse("http://source.example/file")
	if err := SafeRedirect(&http.Request{URL: to}, []*http.Request{{URL: from}}); err != ErrHTTPSDowngrade {
		t.Fatalf("expected HTTPS downgrade rejection, got %v", err)
	}
}
