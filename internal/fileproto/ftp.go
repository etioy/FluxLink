package fileproto

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Read bounded replies. Never echo server text or login commands into errors.
type control struct {
	net.Conn
	in *bufio.Reader
}

func (c *control) command(cmd string) (int, string) {
	if cmd != "" {
		if _, err := io.WriteString(c.Conn, cmd+"\r\n"); err != nil {
			return 0, ""
		}
	}
	prefix := ""
	for i := 0; i < 64; i++ {
		line, err := c.in.ReadSlice('\n')
		if err != nil {
			return 0, ""
		}
		s := strings.TrimRight(string(line), "\r\n")
		if i == 0 {
			if len(s) < 3 {
				return 0, ""
			}
			if len(s) > 3 && s[3] == '-' {
				prefix = s[:3] + " "
				continue
			}
		} else if !strings.HasPrefix(s, prefix) {
			continue
		}
		code, _ := strconv.Atoi(s[:3])
		return code, strings.TrimSpace(s[3:])
	}
	return 0, ""
}
func passivePort(code int, s string) int {
	a, b := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if a < 0 || b <= a {
		return 0
	}
	v := s[a+1 : b]
	if code == 229 && len(v) >= 5 && v[0] == v[1] && v[1] == v[2] && v[2] == v[len(v)-1] {
		p, _ := strconv.ParseUint(v[3:len(v)-1], 10, 16)
		return int(p)
	}
	if code == 227 {
		parts := strings.Split(v, ",")
		if len(parts) == 6 {
			hi, e := strconv.ParseUint(parts[4], 10, 8)
			lo, f := strconv.ParseUint(parts[5], 10, 8)
			if e == nil && f == nil {
				return int(hi*256 + lo)
			}
		}
	}
	return 0
}

func (t Transport) openFTP(ctx context.Context, conn net.Conn, u *url.URL, h map[string]string) (remote, error) {
	var empty remote
	c := control{conn, bufio.NewReader(conn)}
	secure := u.Scheme == "ftps"
	cfg := &tls.Config{RootCAs: t.roots, ServerName: u.Hostname(), MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(2)}
	upgrade := func() error {
		tlsConn := tls.Client(conn, cfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return errors.New("FTPS control TLS verification or handshake failed")
		}
		c.Conn = tlsConn
		c.in.Reset(tlsConn)
		return nil
	}
	implicit := secure && (u.Port() == "" || u.Port() == "990")
	if implicit {
		if err := upgrade(); err != nil {
			return empty, err
		}
	}
	if code, _ := c.command(""); code != 220 {
		return empty, errors.New("invalid FTP greeting")
	}
	if secure && !implicit {
		if code, _ := c.command("AUTH TLS"); code != 234 {
			return empty, errors.New("server refused explicit FTPS")
		}
		if err := upgrade(); err != nil {
			return empty, err
		}
	}
	user, pass := h["FileUser"], h["FilePassword"]
	if user == "" {
		user, pass = "anonymous", "anonymous@"
	}
	code, _ := c.command("USER " + user)
	if code == 331 {
		code, _ = c.command("PASS " + pass)
	}
	if code != 230 {
		return empty, errors.New("FTP login denied")
	}
	if secure {
		for _, cmd := range []string{"PBSZ 0", "PROT P"} {
			if code, _ := c.command(cmd); code != 200 {
				return empty, errors.New("FTPS requires encrypted data transfers")
			}
		}
	}
	if code, _ := c.command("TYPE I"); code != 200 {
		return empty, errors.New("FTP binary mode unavailable")
	}
	size := int64(-1)
	if code, s := c.command("SIZE " + u.Path); code == 213 {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			return empty, errors.New("invalid FTP file size")
		}
		size = n
	}
	tag := ""
	if code, m := c.command("MDTM " + u.Path); code == 213 && size > 0 {
		if _, err := time.Parse("20060102150405", m); err == nil {
			if code, _ := c.command("REST 0"); code == 350 {
				tag = fmt.Sprintf("\"%d-%s\"", size, m)
			}
		}
	}
	return remote{size: size, tag: tag, open: func(start int64) (io.Reader, error) {
		code, reply := c.command("EPSV")
		if code != 229 {
			code, reply = c.command("PASV")
		}
		port := passivePort(code, reply)
		if port < 1024 {
			return nil, errors.New("no safe passive FTP data port")
		}
		// Never follow a PASV-supplied address or resolve the host a second time.
		host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
		if err != nil {
			return nil, err
		}
		data, err := t.Dial(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			return nil, err
		}
		stop := context.AfterFunc(ctx, func() { data.Close() })
		closeData := func() { stop(); data.Close() }
		if start != 0 {
			if code, _ := c.command(fmt.Sprintf("REST %d", start)); code != 350 {
				closeData()
				return nil, errors.New("FTP restart refused")
			}
		}
		code, _ = c.command("RETR " + u.Path)
		if code != 125 && code != 150 {
			closeData()
			return nil, errors.New("FTP file inaccessible or transfer denied")
		}
		var rd io.Reader = data
		if secure {
			tlsData := tls.Client(data, cfg)
			data.SetDeadline(time.Now().Add(20 * time.Second))
			if err := tlsData.HandshakeContext(ctx); err != nil {
				closeData()
				return nil, errors.New("FTPS data TLS verification or handshake failed")
			}
			data.SetDeadline(time.Time{})
			rd = tlsData
		}
		return &body{&ftpReader{rd, &c, size - start}, closeData}, nil
	}}, nil
}

type ftpReader struct {
	io.Reader
	ctrl      *control
	remaining int64
}

func (f *ftpReader) Read(p []byte) (int, error) {
	n, err := f.Reader.Read(p)
	if f.remaining >= 0 {
		f.remaining -= int64(n)
		if f.remaining == 0 && err == nil {
			// Require a successful completion reply before committing the last bytes.
			var extra [1]byte
			if count, e := f.Reader.Read(extra[:]); count != 0 || e != io.EOF {
				return 0, errors.New("FTP file size changed or interrupted transfer")
			}
			err = io.EOF
		}
		if err != nil && err != io.EOF {
			return 0, err
		}
	}
	if err == io.EOF {
		f.ctrl.SetReadDeadline(time.Now().Add(15 * time.Second))
		if code, _ := f.ctrl.command(""); code != 226 && code != 250 {
			return 0, errors.New("FTP transfer interrupted")
		}
	}
	return n, err
}
