package core

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/StrStark/advance-download-manager/internal/fileproto"
)

var ErrHTTPSDowngrade = errors.New("refusing HTTPS downgrade")

// SafeRedirect prevents HTTPS downloads from being redirected to plaintext
// HTTP and removes credential-bearing headers when the origin changes.
func SafeRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	if req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return errors.New("refusing redirect to unsupported URL")
	}
	previous := via[len(via)-1]
	if strings.EqualFold(previous.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
		return ErrHTTPSDowngrade
	}
	for _, hop := range via {
		if !sameOrigin(hop.URL, req.URL) {
			// net/http can copy the initial headers again on each redirect.
			// Preserve only engine-controlled range mechanics across origins.
			for name := range req.Header {
				switch name {
				case "Range", "If-Range", "Accept-Encoding":
				default:
					req.Header.Del(name)
				}
			}
			if req.Header != nil {
				req.Header.Set("User-Agent", DefaultUserAgent)
			}
			break
		}
	}
	return nil
}

func validateDownloadURL(raw string, headers map[string]string, allowHTTP bool) error {
	if strings.ContainsAny(raw, " \t\r\n\\") {
		return errors.New("invalid URL; encode spaces and special characters")
	}
	u, err := url.Parse(raw)
	if err == nil && fileproto.Supported(u.Scheme) {
		return fileproto.Validate(u, headers, allowHTTP)
	}
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("use HTTP, HTTPS, FTP, FTPS or SFTP without embedded credentials")
	}
	if u.Scheme == "http" {
		if !allowHTTP {
			return errors.New("confirm the insecure HTTP download before continuing")
		}
		for name := range headers {
			if !strings.EqualFold(name, "User-Agent") {
				return errors.New("HTTP downloads cannot use cookies, referrers or custom headers; use HTTPS")
			}
		}
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}
