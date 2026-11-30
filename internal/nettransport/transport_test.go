package nettransport

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"

	"github.com/StrStark/advance-download-manager/internal/links"
)

func TestDirectTransportConfiguration(t *testing.T) {
	transport := NewDirect(nil)
	if transport.Proxy != nil {
		t.Fatal("direct transport must not use a proxy")
	}
	if transport.ForceAttemptHTTP2 {
		t.Fatal("direct transport must preserve the existing HTTP/2 setting")
	}
	if transport.MaxIdleConns != 128 || transport.MaxIdleConnsPerHost != 32 {
		t.Fatalf("unexpected idle connection limits: %d / %d", transport.MaxIdleConns, transport.MaxIdleConnsPerHost)
	}
	if transport.IdleConnTimeout != 60*time.Second ||
		transport.TLSHandshakeTimeout != 15*time.Second ||
		transport.ResponseHeaderTimeout != 30*time.Second {
		t.Fatal("direct transport timeouts changed")
	}
	if transport.DisableCompression {
		t.Fatal("direct transport compression behavior changed")
	}
	if transport.DialContext == nil || transport.TLSClientConfig != nil {
		t.Fatal("direct transport must use its configured dialer and standard TLS verification")
	}
}

func TestDirectDialerPropagatesLinkSocketControl(t *testing.T) {
	dialer := newDialer(&links.Link{ID: "wifi", Name: "wlan0", Handle: 42})
	if dialer.Timeout != 20*time.Second || dialer.KeepAlive != 30*time.Second {
		t.Fatalf("unexpected dialer settings: timeout=%s keepalive=%s", dialer.Timeout, dialer.KeepAlive)
	}
	if dialer.Control == nil {
		t.Fatal("link-bound dialer has no socket control callback")
	}

	raw := &recordingRawConn{}
	if err := dialer.Control("tcp", "example.test:443", raw); err != nil {
		t.Fatal(err)
	}
	if !raw.called {
		t.Fatal("link socket control was not propagated to the raw connection")
	}
}

func TestDirectDialerLeavesDefaultRouteUnbound(t *testing.T) {
	if dialer := newDialer(nil); dialer.Control != nil {
		t.Fatal("nil link must preserve OS default routing")
	}
}

func TestDirectTransportClosesIdleConnections(t *testing.T) {
	idle := make(chan struct{}, 1)
	closed := make(chan struct{}, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "ok")
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateIdle:
			idle <- struct{}{}
		case http.StateClosed:
			closed <- struct{}{}
		}
	}
	server.Start()
	defer server.Close()

	transport := NewDirect(nil)
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport}).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		_ = response.Body.Close()
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-idle:
	case <-time.After(5 * time.Second):
		t.Fatal("connection did not become idle")
	}

	transport.CloseIdleConnections()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("idle connection was not closed")
	}
}

type recordingRawConn struct {
	called bool
}

func (c *recordingRawConn) Control(func(uintptr)) error {
	c.called = true
	return nil
}

func (*recordingRawConn) Read(func(uintptr) bool) error  { return nil }
func (*recordingRawConn) Write(func(uintptr) bool) error { return nil }

var _ syscall.RawConn = (*recordingRawConn)(nil)
