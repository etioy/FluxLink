// Package fileproto adapts file protocols to the engine's existing request,
// range and cancellation contracts. No default dialer or HTTP fallback.
package fileproto

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Dial func(context.Context, string, string) (net.Conn, error)
type Transport struct {
	Dial  Dial
	roots *x509.CertPool
}

func Supported(s string) bool { return s == "ftp" || s == "ftps" || s == "sftp" }

func Validate(u *url.URL, h map[string]string, confirmed bool) error {
	if u.User != nil || u.Hostname() == "" || u.Path == "" || strings.HasSuffix(u.Path, "/") || strings.ContainsAny(u.Path, "\r\n\x00") || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("use a direct file path without embedded credentials, query or fragment")
	}
	if u.Scheme == "ftp" {
		if !confirmed {
			return errors.New("confirm unencrypted FTP first")
		}
		if len(h) > 0 {
			return errors.New("plain FTP is anonymous only; use FTPS for credentials")
		}
	}
	for k, v := range h {
		if (k != "FileUser" && k != "FilePassword" && !(k == "HostKey" && u.Scheme == "sftp")) || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("invalid file protocol credentials or unsupported headers")
		}
	}
	if (h["FileUser"] == "") != (h["FilePassword"] == "") {
		return errors.New("provide both username and password")
	}
	if u.Scheme == "sftp" {
		fingerprint, err := base64.RawStdEncoding.Strict().DecodeString(strings.TrimPrefix(h["HostKey"], "SHA256:"))
		if err != nil || len(fingerprint) != 32 || h["FileUser"] == "" || !strings.HasPrefix(h["HostKey"], "SHA256:") {
			return errors.New("SFTP requires username, password and trusted SHA256 host fingerprint")
		}
	}
	return nil
}

type key struct{}

func WithCredentials(r *http.Request, h map[string]string) {
	*r = *r.WithContext(context.WithValue(r.Context(), key{}, h))
}

type remote struct {
	size      int64
	tag       string
	open      func(int64) (io.Reader, error)
	closeFile func() error
}
type body struct {
	io.Reader
	close func()
}

func (b *body) Close() error { b.close(); return nil }

func (t Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx, u := r.Context(), r.URL
	h, _ := ctx.Value(key{}).(map[string]string)
	if err := Validate(u, h, true); err != nil {
		return nil, err
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"sftp": "22", "ftp": "21", "ftps": "990"}[u.Scheme]
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	trace := httptrace.ContextClientTrace(ctx)
	if trace != nil && trace.GetConn != nil {
		trace.GetConn(addr)
	}
	c, err := t.Dial(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	var f remote
	cleanup := func() {
		if f.closeFile != nil && ctx.Err() == nil {
			c.SetDeadline(time.Now().Add(time.Second))
			f.closeFile()
		}
		stop()
		c.Close()
	}
	handedOff := false
	defer func() {
		if !handedOff {
			cleanup()
		}
	}()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	if u.Scheme == "sftp" {
		f, err = openSSH(c, addr, u.Path, h)
	} else {
		f, err = t.openFTP(ctx, c, u, h)
	}
	if err != nil {
		return nil, err
	}
	res := &http.Response{Request: r, Header: make(http.Header), StatusCode: 200, Status: "200 OK", ContentLength: f.size, Body: http.NoBody}
	if f.tag != "" && f.size > 0 {
		res.Header.Set("Accept-Ranges", "bytes")
		res.Header.Set("ETag", f.tag)
	}
	if r.Method == http.MethodHead {
		return res, nil
	}
	if r.Method != http.MethodGet {
		return nil, errors.New("unsupported file request")
	}
	start, end := int64(0), f.size-1
	if value := r.Header.Get("Range"); value != "" {
		if _, err := fmt.Sscanf(value, "bytes=%d-%d", &start, &end); err != nil || start < 0 || end < start || end >= f.size || f.tag == "" || r.Header.Get("If-Range") != f.tag {
			return nil, errors.New("remote file changed or range unavailable; restart download")
		}
		res.StatusCode, res.Status, res.ContentLength = 206, "206 Partial Content", end-start+1
		res.Header.Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(f.size, 10))
	}
	reader, err := f.open(start)
	if err != nil {
		return nil, err
	}
	closeAll := cleanup
	if rc, ok := reader.(io.Closer); ok {
		closeAll = func() { rc.Close(); cleanup() }
	}
	if res.ContentLength >= 0 {
		reader = io.LimitReader(reader, res.ContentLength)
	}
	c.SetDeadline(time.Time{})
	if trace != nil && trace.GotConn != nil {
		trace.GotConn(httptrace.GotConnInfo{Conn: c})
	}
	res.Body = &body{reader, closeAll}
	handedOff = true
	return res, nil
}
