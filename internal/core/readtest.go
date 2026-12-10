package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const readTestLimit = 64 << 20

type ReadTestResult struct {
	Bytes   int64   `json:"bytes"`
	Seconds float64 `json:"seconds"`
	Kind    string  `json:"kind"`
	Status  int     `json:"status"`
}

// ReadTest makes one bounded request over the explicitly selected route and
// discards the response body. It never changes the job or stores the payload.
func (m *Manager) ReadTest(ctx context.Context, id string) (ReadTestResult, error) {
	var result ReadTestResult
	m.mu.Lock()
	if len(m.runners) != 0 || m.readTestRunning {
		m.mu.Unlock()
		return result, errors.New("pause all downloads and wait for them to stop before running the read test")
	}
	saved := m.jobs[id]
	if saved == nil {
		m.mu.Unlock()
		return result, errors.New("download no longer exists")
	}
	job := *saved
	m.readTestRunning = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.readTestRunning = false
		m.mu.Unlock()
	}()
	if !strings.HasPrefix(strings.ToLower(job.URL), "https://") || validateDownloadURL(job.URL, job.Headers, false) != nil {
		return result, errors.New("the read test requires an HTTPS download")
	}
	selected := func() (Route, error) {
		settings := m.Settings()
		if settings.SpeedLimit > 0 {
			return Route{}, errors.New("set the global speed limit to Unlimited for a valid comparison")
		}
		if settings.MultiLink || len(settings.Links) != 1 ||
			(settings.Links[0] != "kind:wifi" && settings.Links[0] != "kind:cellular") {
			return Route{}, errors.New("select Wi-Fi or Mobile only before running the read test")
		}
		routes, err := m.routesFor(&job)
		if err != nil || len(routes) != 1 || "kind:"+routes[0].Kind != settings.Links[0] {
			return Route{}, errors.New("the selected network is unavailable")
		}
		return routes[0], nil
	}
	route, err := selected()
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// Use the existing routing policy throughout the sample. A route change
	// or a concurrent download invalidates the comparison.
	go func() {
		tick := time.NewTicker(400 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				current, err := selected()
				if err != nil || current.ID != route.ID || current.Client != route.Client || m.ActiveCount() != 0 {
					cancel()
					return
				}
			}
		}
	}()
	host := jobHost(job.URL)
	if !m.acquireConnection(ctx, host, route.Kind) {
		return result, errors.New("could not acquire a connection for the read test")
	}
	defer m.releaseConnection(host, route.Kind)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, job.URL, nil)
	if err != nil {
		return result, errors.New("invalid test URL")
	}
	applyHeadersForURL(req, job.Headers, job.URL)
	limit := int64(readTestLimit)
	if job.Size > 0 {
		limit = min(limit, job.Size)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit-1))
	if job.ETag != "" {
		req.Header.Set("If-Range", job.ETag)
	}
	resp, err := route.Client.Do(req)
	if err != nil {
		return result, errors.New("could not start the read test on the selected network")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return result, fmt.Errorf("read test returned HTTP %d", resp.StatusCode)
	}
	encoding := resp.Header.Get("Content-Encoding")
	size := resp.ContentLength
	if resp.StatusCode == http.StatusPartialContent {
		rangeHeader := resp.Header.Get("Content-Range")
		size = parseContentRangeTotal(rangeHeader)
		if contentRangeStart(rangeHeader) != 0 || size <= 0 {
			return result, errors.New("the read test received an invalid byte range")
		}
	}
	if (encoding != "" && !strings.EqualFold(encoding, "identity")) || (job.Size > 0 && size >= 0 && size != job.Size) {
		return result, errors.New("server returned a different representation for the read test")
	}
	if tag := resp.Header.Get("ETag"); job.ETag != "" && tag != "" && tag != job.ETag {
		return result, errors.New("the file changed since this download was added")
	}
	start := time.Now()
	n, err := io.CopyN(io.Discard, resp.Body, limit)
	if ctx.Err() == context.Canceled {
		return result, errors.New("read test cancelled or network changed")
	}
	if n == 0 || (err != nil && !errors.Is(err, io.EOF) && !errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return result, errors.New("read test did not receive a usable sample")
	}
	return ReadTestResult{Bytes: n, Seconds: time.Since(start).Seconds(), Kind: route.Kind, Status: resp.StatusCode}, nil
}
