// Package sftptest is an SFTP server on this machine for tests.
package sftptest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The one account of the server.
const (
	User     = "backup"
	Password = "a server password"
)

// Server is an SSH server that serves a directory.
type Server struct {
	Dir         string
	Port        int
	Fingerprint string
	// PrivateKey logs the account in instead of the password.
	PrivateKey string
	// Logins counts the attempts to log in.
	Logins atomic.Int32

	mu    sync.Mutex
	conns []net.Conn
}

func newKey(t testing.TB) (ssh.Signer, string) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	return signer, string(pem.EncodeToMemory(block))
}

// New starts a server that stops with the test.
func New(t testing.TB) *Server {
	t.Helper()
	host, _ := newKey(t)
	client, private := newKey(t)
	s := &Server{Dir: t.TempDir(), Fingerprint: ssh.FingerprintSHA256(host.PublicKey()), PrivateKey: private}
	denied := errors.New("denied")
	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			s.Logins.Add(1)
			if c.User() == User && string(password) == Password {
				return nil, nil
			}
			return nil, denied
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			s.Logins.Add(1)
			if c.User() == User && bytes.Equal(key.Marshal(), client.PublicKey().Marshal()) {
				return nil, nil
			}
			return nil, denied
		},
	}
	config.AddHostKey(host)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Port = listener.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() {
		_ = listener.Close()
		s.Drop()
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
			go s.serve(conn, config)
		}
	}()
	return s
}

// Drop cuts all connections.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

func (s *Server) serve(conn net.Conn, config *ssh.ServerConfig) {
	defer conn.Close()
	_, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for offered := range channels {
		channel, requests, err := offered.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range requests {
				_ = r.Reply(r.Type == "subsystem", nil)
				if r.Type != "subsystem" {
					continue
				}
				go func() {
					server, err := sftp.NewServer(channel, sftp.WithServerWorkingDirectory(s.Dir))
					if err == nil {
						_ = server.Serve()
					}
					_ = channel.Close()
				}()
			}
		}()
	}
}
