package fileproto

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFTPSControlAndDataVerification(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	cfg := &tls.Config{Certificates: srv.TLS.Certificates, MinVersion: tls.VersionTLS12}
	for _, trusted := range []bool{false, true} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		done := make(chan bool, 1)
		go func() {
			success := false
			defer func() { done <- success }()
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(6 * time.Second))
			fmt.Fprint(c, "220 ready\r\n")
			line, _ := bufio.NewReader(c).ReadString('\n')
			if line != "AUTH TLS\r\n" {
				return
			}
			fmt.Fprint(c, "234 begin\r\n")
			ctl := tls.Server(c, cfg)
			if ctl.Handshake() != nil {
				return
			}
			s := bufio.NewScanner(ctl)
			for _, pair := range [][2]string{{"USER tester", "331 pass"}, {"PASS demo", "230 ok"}, {"PBSZ 0", "200 ok"}, {"PROT P", "200 ok"}, {"TYPE I", "200 ok"}, {"SIZE /file", "213 7"}, {"MDTM /file", "502 no"}, {"EPSV", ""}} {
				if !s.Scan() || s.Text() != pair[0] {
					return
				}
				if pair[1] != "" {
					fmt.Fprint(ctl, pair[1]+"\r\n")
				}
			}
			dl, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return
			}
			defer dl.Close()
			fmt.Fprintf(ctl, "229 (|||%d|)\r\n", dl.Addr().(*net.TCPAddr).Port)
			if !s.Scan() || s.Text() != "RETR /file" {
				return
			}
			d, err := dl.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(ctl, "150 data\r\n")
			data := tls.Server(d, cfg)
			data.SetDeadline(time.Now().Add(5 * time.Second))
			_, err = data.Write([]byte("payload"))
			data.Close()
			if err != nil {
				return
			}
			fmt.Fprint(ctl, "226 done\r\n")
			success = true
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		tr := Transport{Dial: (&net.Dialer{}).DialContext}
		if trusted {
			tr.roots = roots
		}
		r, _ := http.NewRequestWithContext(ctx, "GET", "ftps://"+l.Addr().String()+"/file", nil)
		WithCredentials(r, map[string]string{"FileUser": "tester", "FilePassword": "demo"})
		res, err := tr.RoundTrip(r)
		if trusted {
			if err != nil {
				t.Fatal(err)
			}
			b, e := io.ReadAll(res.Body)
			res.Body.Close()
			if e != nil || string(b) != "payload" {
				t.Fatalf("bad FTPS payload: %v", e)
			}
		} else if err == nil || !strings.Contains(err.Error(), "TLS") {
			t.Fatal("untrusted TLS accepted")
		}
		cancel()
		if <-done != trusted {
			t.Fatal("unexpected FTPS negotiation")
		}
	}
}
