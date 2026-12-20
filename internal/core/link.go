package core

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// ResolveTargets uses the same naming and link rules as newJobLocked.
func ResolveTargets(requests []AddRequest) []AddRequest {
	out := make([]AddRequest, len(requests))
	for i, r := range requests {
		u := directLink(strings.TrimSpace(r.URL))
		name := SanitizeFilename(r.Filename)
		if strings.TrimSpace(r.Filename) == "" {
			name = FilenameFromURLString(u)
		}
		out[i] = AddRequest{URL: u, Filename: name}
	}
	return out
}

// Change only recognized public file shares. Never re-encode signed URLs.
func directLink(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Scheme != "https" || u.Port() != "" {
		return raw
	}
	p := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	switch strings.ToLower(u.Hostname()) {
	case "www.dropbox.com", "dropbox.com":
		if !(len(p) >= 3 && p[0] == "s" || len(p) >= 4 && p[0] == "scl" && p[1] == "fi") {
			return raw
		}
		if u.Query().Get("dl") == "1" {
			return raw
		}
		var keep []string
		for _, arg := range strings.Split(u.RawQuery, "&") {
			key, _, _ := strings.Cut(arg, "=")
			if key != "dl" && key != "raw" && arg != "" {
				keep = append(keep, arg)
			}
		}
		u.RawQuery = strings.Join(append(keep, "dl=1"), "&")
		return u.String()
	case "drive.google.com":
		var id string
		if len(p) >= 3 && p[0] == "file" && p[1] == "d" {
			id = p[2]
		} else if u.Path == "/open" {
			id = u.Query().Get("id")
		}
		if id == "" || strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "" {
			return raw
		}
		q := url.Values{"id": {id}, "export": {"download"}}
		if k := u.Query().Get("resourcekey"); k != "" {
			q.Set("resourcekey", k)
		}
		return "https://drive.google.com/uc?" + q.Encode()
	}
	return raw
}

func checkLanding(raw string, r *http.Response) error {
	if r.StatusCode < 200 || r.StatusCode >= 300 || !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "text/html") || strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Disposition")), "attachment") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	for _, link := range []*url.URL{u, r.Request.URL} {
		switch strings.ToLower(link.Hostname()) {
		case "drive.google.com", "drive.usercontent.google.com", "accounts.google.com", "dropbox.com", "www.dropbox.com", "github.com":
			return errors.New("file unavailable: use a direct public asset link; sign-in or browser confirmation may be required")
		}
	}
	return nil
}

// TransferError keeps signed URLs out of persisted error messages and previews.
func TransferError(err error) string {
	var request *url.Error
	if errors.As(err, &request) {
		if request.Err == nil || strings.Contains(request.Err.Error(), "://") {
			return "request failed; check the link or network"
		}
		return request.Err.Error()
	}
	return err.Error()
}

func statusError(code int) string {
	switch code {
	case 401:
		return "authentication required (401)"
	case 403:
		return "access denied or link expired (403)"
	case 404:
		return "file not found or private (404)"
	case 410:
		return "link expired or file removed (410)"
	case 429:
		return "server rate limit reached (429)"
	}
	return "server returned " + http.StatusText(code)
}
