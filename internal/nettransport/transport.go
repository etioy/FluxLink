// Package nettransport constructs direct HTTP transports for a selected link.
package nettransport

import (
	"context"
	"net"
	"net/http"
	"net/http/httptrace"
	"time"

	"github.com/StrStark/advance-download-manager/internal/fileproto"
	"github.com/StrStark/advance-download-manager/internal/links"
)

// NewDirect returns an HTTP transport that uses the OS default route when link
// is nil, or binds new sockets to link otherwise. It never uses an environment
// proxy.
func NewDirect(link *links.Link) *http.Transport {
	dialer := newDialer(link)
	t := &http.Transport{
		DialContext:           dialContext(link, dialer),
		Proxy:                 nil,
		ForceAttemptHTTP2:     false, // Segmented downloads use separate TCP connections.
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	adapter := fileproto.Transport{Dial: t.DialContext}
	for _, scheme := range []string{"ftp", "ftps", "sftp"} {
		t.RegisterProtocol(scheme, adapter)
	}
	return t
}

func dialContext(link *links.Link, dialer *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	if link == nil || (link.Handle == 0 && len(link.DNSServers) == 0) {
		return dialer.DialContext
	}
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			for _, server := range link.DNSServers {
				if conn, err := dialer.DialContext(ctx, "udp", net.JoinHostPort(server, "53")); err == nil {
					return conn, nil
				}
			}
			return nil, net.ErrClosed
		},
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip != nil {
			return dialer.DialContext(ctx, network, address)
		}
		var ips []net.IP
		if link.Handle != 0 {
			trace := httptrace.ContextClientTrace(ctx)
			if trace != nil && trace.DNSStart != nil {
				trace.DNSStart(httptrace.DNSStartInfo{Host: host})
			}
			ips, err = links.AndroidLookup(ctx, *link, host)
			if trace != nil && trace.DNSDone != nil {
				trace.DNSDone(httptrace.DNSDoneInfo{Err: err})
			}
		} else {
			ips, err = resolver.LookupIP(ctx, "ip", host)
		}
		if err != nil {
			return nil, err
		}
		var last error
		for _, ip := range ips {
			conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return conn, nil
			}
			last = e
		}
		if last == nil {
			last = net.ErrClosed
		}
		return nil, last
	}
}

func newDialer(link *links.Link) *net.Dialer {
	dialer := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
	if link != nil {
		dialer.Control = links.Control(*link)
	}
	return dialer
}
