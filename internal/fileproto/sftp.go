package fileproto

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func openSSH(c net.Conn, addr, path string, h map[string]string) (remote, error) {
	var empty remote
	mismatch := errors.New("SFTP host key mismatch; verify the SHA256 fingerprint with the server owner")
	algorithms := ssh.SupportedAlgorithms()
	cfg := &ssh.ClientConfig{
		Config:            ssh.Config{Ciphers: algorithms.Ciphers, MACs: algorithms.MACs, KeyExchanges: algorithms.KeyExchanges},
		HostKeyAlgorithms: algorithms.HostKeys,
		User:              h["FileUser"], Auth: []ssh.AuthMethod{ssh.Password(h["FilePassword"])},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if subtle.ConstantTimeCompare([]byte(ssh.FingerprintSHA256(k)), []byte(h["HostKey"])) != 1 {
				return mismatch
			}
			return nil
		}}
	conn, ch, req, err := ssh.NewClientConn(c, addr, cfg)
	if errors.Is(err, mismatch) {
		return empty, mismatch
	}
	if err != nil {
		return empty, errors.New("SSH handshake or authentication failed")
	}
	client, err := sftp.NewClient(ssh.NewClient(conn, ch, req), sftp.UseConcurrentReads(false))
	if err != nil {
		return empty, errors.New("SFTP subsystem unavailable")
	}
	file, err := client.Open(path)
	if err != nil {
		return empty, errors.New("SFTP file not found or access denied")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 {
		return empty, errors.New("SFTP requires an accessible regular file")
	}
	tag := ""
	if info.ModTime().Unix() > 0 {
		tag = fmt.Sprintf("\"%d-%d\"", info.Size(), info.ModTime().Unix())
	}
	return remote{size: info.Size(), tag: tag, closeFile: file.Close, open: func(off int64) (io.Reader, error) {
		// ReadAt avoids a shared cursor. The transport closes the underlying socket
		// directly on cancellation rather than waiting on a remote CLOSE reply.
		return io.NewSectionReader(file, off, info.Size()-off), nil
	}}, nil
}
