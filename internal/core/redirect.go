package core

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

var ErrHTTPSDowngrade = errors.New("refusing HTTPS downgrade")

// SafeRedirect prevents HTTPS downloads from being redirected to plaintext
// HTTP and removes credential-bearing headers when the origin changes.
func SafeRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	previous := via[len(via)-1]
	if strings.EqualFold(previous.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
		return ErrHTTPSDowngrade
	}
	if !sameOrigin(previous.URL, req.URL) {
		for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
			req.Header.Del(name)
		}
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}
