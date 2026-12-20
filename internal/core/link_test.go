package core

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestProviderLinks(t *testing.T) {
	for in, want := range map[string]string{
		"https://drive.google.com/file/d/Ab-1/view?usp=sharing&resourcekey=k": "https://drive.google.com/uc?export=download&id=Ab-1&resourcekey=k",
		"https://www.dropbox.com/scl/fi/a/file%20one.zip?rlkey=a%2Fb+z&dl=0":  "https://www.dropbox.com/scl/fi/a/file%20one.zip?rlkey=a%2Fb+z&dl=1",
		"https://github.com/org/repo/releases/download/v1/a.mp4?sig=A%2B%3D":  "https://github.com/org/repo/releases/download/v1/a.mp4?sig=A%2B%3D",
		"https://drive.google.com.test/file/d/aaa/view":                       "https://drive.google.com.test/file/d/aaa/view",
	} {
		if got := directLink(in); got != want {
			t.Fatal(got)
		}
	}
	req, _ := http.NewRequest("GET", "https://accounts.google.com/login", nil)
	if checkLanding("https://drive.google.com/uc?id=aaa", &http.Response{Request: req, StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}}) == nil {
		t.Fatal("accepted login HTML")
	}
	for _, raw := range []string{"ftp://host/f", "ftps://u:pw@host/file", "ftp://host/a%0d%0aQUIT", "sftp://host/file", "magnet:?xt=abc"} {
		if validateDownloadURL(raw, nil, false) == nil {
			t.Fatal(raw)
		}
	}
	if validateDownloadURL("ftp://host/f", map[string]string{"FilePassword": "secret"}, true) == nil {
		t.Fatal("plaintext password")
	}
}

func TestSignedErrorRedaction(t *testing.T) {
	e := &url.Error{Op: "Get", URL: "https://host/file?token=secret", Err: fmt.Errorf("connection failed")}
	if strings.Contains(TransferError(e), "secret") {
		t.Fatal("signed query in error")
	}
}

func TestSignedRedirectDownload(t *testing.T) {
	data := randomData(3 << 20)
	ts := &testServer{data: data}
	const path = "/video%2Fa%20b.mp4?x=3&sig=X%2B+%3D&x=4"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			http.Error(w, "auth", 401)
			return
		}
		if r.URL.Path == "/short" {
			http.Redirect(w, r, path, 302)
			return
		}
		if r.RequestURI != path {
			t.Error("signed URL modified")
		}
		ts.ServeHTTP(w, r)
	}))
	defer srv.Close()
	m, _, cancel := newTestManager(t)
	defer cancel()
	client := srv.Client()
	client.CheckRedirect = SafeRedirect
	m.SetRouter(fakeRouter{routes: []Route{{ID: "w", Kind: "wifi", Client: client}}})
	j, err := m.Add(AddRequest{URL: srv.URL + "/short", Headers: map[string]string{"Authorization": "Bearer test"}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitStatus(t, m, j.ID, StatusCompleted, 10*time.Second)
	checkFile(t, done.Path(), data)
}

func localServer(t *testing.T, serve func(net.Conn)) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); c.SetDeadline(time.Now().Add(12 * time.Second)); serve(c) }()
		}
	}()
	return l.Addr().String()
}

func TestSFTPHostPinAndRangeIntegrity(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	var attempts atomic.Int32
	cfg := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		attempts.Add(1)
		if meta.User() != "tester" || string(p) != "test-pass" {
			return nil, fmt.Errorf("denied")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	data := randomData(5<<20 + 123)
	handlers := sftp.InMemHandler()
	f, err := handlers.FilePut.Filewrite(&sftp.Request{Filepath: "/test file.bin", Flags: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	addr := localServer(t, func(c net.Conn) {
		client, chs, reqs, err := ssh.NewServerConn(c, cfg)
		if err != nil {
			return
		}
		defer client.Close()
		go ssh.DiscardRequests(reqs)
		ch, ok := <-chs
		if !ok {
			return
		}
		session, requests, err := ch.Accept()
		if err != nil {
			return
		}
		for req := range requests {
			if req.Type == "subsystem" {
				req.Reply(true, nil)
				s := sftp.NewRequestServer(session, handlers)
				defer s.Close()
				s.Serve()
				return
			}
			req.Reply(false, nil)
		}
	})
	m, _, cancel := newTestManager(t)
	defer cancel()
	raw := "sftp://" + addr + "/test%20file.bin"
	h := map[string]string{"FileUser": "tester", "FilePassword": "test-pass", "HostKey": "SHA256:" + strings.Repeat("A", 43)}
	if _, err := Probe(context.Background(), m.Client(), raw, h); err == nil || !strings.Contains(err.Error(), "mismatch") || attempts.Load() != 0 {
		t.Fatalf("pin failure: %v", err)
	}
	h["HostKey"] = ssh.FingerprintSHA256(signer.PublicKey())
	j, err := m.Add(AddRequest{URL: raw, Headers: h, Connections: 3})
	if err != nil {
		t.Fatal(err)
	}
	done := waitStatus(t, m, j.ID, StatusCompleted, 15*time.Second)
	checkFile(t, done.Path(), data)
	if !done.Resumable || attempts.Load() < 3 || done.PublicView().Headers != nil {
		t.Fatal("missing segmentation or exposed credentials")
	}
}

func TestFTPRangeAndStream(t *testing.T) {
	for _, ranges := range []bool{true, false} {
		data := randomData(4<<20 + 37)
		var offsets atomic.Int32
		addr := localServer(t, func(c net.Conn) {
			fmt.Fprint(c, "220 FTP ready\r\n")
			s := bufio.NewScanner(c)
			var l net.Listener
			var off int
			for s.Scan() {
				cmd, arg, _ := strings.Cut(s.Text(), " ")
				switch cmd {
				case "USER":
					fmt.Fprint(c, "331 password\r\n")
				case "PASS":
					fmt.Fprint(c, "230 logged in\r\n")
				case "TYPE":
					fmt.Fprint(c, "200 binary\r\n")
				case "SIZE":
					fmt.Fprintf(c, "213 %d\r\n", len(data))
				case "MDTM":
					fmt.Fprint(c, "213 20260201120000\r\n")
				case "REST":
					if !ranges {
						fmt.Fprint(c, "502 unsupported\r\n")
						continue
					}
					fmt.Sscan(arg, &off)
					if off > 0 {
						offsets.Add(1)
					}
					fmt.Fprint(c, "350 ok\r\n")
				case "EPSV":
					var err error
					l, err = net.Listen("tcp", "127.0.0.1:0")
					if err != nil {
						return
					}
					defer l.Close()
					fmt.Fprintf(c, "229 passive (|||%d|)\r\n", l.Addr().(*net.TCPAddr).Port)
				case "RETR":
					if arg != "/test file.bin" {
						return
					}
					d, err := l.Accept()
					if err != nil {
						return
					}
					fmt.Fprint(c, "150 data\r\n")
					d.Write(data[off:])
					d.Close()
					fmt.Fprint(c, "226 done\r\n")
					return
				default:
					return
				}
			}
		})
		m, _, cancel := newTestManager(t)
		defer cancel()
		j, err := m.Add(AddRequest{URL: "ftp://" + addr + "/test%20file.bin", Connections: 3, AllowHTTP: true})
		if err != nil {
			t.Fatal(err)
		}
		done := waitStatus(t, m, j.ID, StatusCompleted, 10*time.Second)
		checkFile(t, done.Path(), data)
		if done.Resumable != ranges || (offsets.Load() > 0) != ranges {
			t.Fatal("wrong REST handling")
		}
	}
}

func TestFileTransferCancellation(t *testing.T) {
	for _, scheme := range []string{"ftp", "ftps", "sftp"} {
		accepted := make(chan struct{}, 2)
		addr := localServer(t, func(c net.Conn) {
			accepted <- struct{}{}
			var b [4096]byte
			for {
				if _, err := c.Read(b[:]); err != nil {
					return
				}
			}
		})
		ctx, stop := context.WithCancel(context.Background())
		m, _, cancel := newTestManager(t)
		defer cancel()
		ch := make(chan error, 1)
		var h map[string]string
		if scheme == "sftp" {
			h = map[string]string{"FileUser": "test", "FilePassword": "pw", "HostKey": "SHA256:" + strings.Repeat("A", 43)}
		}
		go func() { _, err := Probe(ctx, m.Client(), scheme+"://"+addr+"/file", h); ch <- err }()
		select {
		case <-accepted:
		case <-time.After(3 * time.Second):
			t.Fatal("no connection")
		}
		stop()
		select {
		case err := <-ch:
			if err == nil {
				t.Fatal("no cancellation")
			}
		case <-time.After(time.Second):
			t.Fatal("cancel blocked")
		}
	}
}
