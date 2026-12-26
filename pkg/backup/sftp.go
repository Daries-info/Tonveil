package backup

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// connectTimeout bounds connecting and logging in.
const connectTimeout = 20 * time.Second

// hostKeyAlgorithms fixes which of a server's host keys is asked for, so the
// fingerprint stays the same between the confirmation and later runs.
var hostKeyAlgorithms = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384,
	ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}

// HostKey is what a server identifies itself with.
type HostKey struct {
	// Fingerprint is "SHA256:..." as ssh-keygen prints it.
	Fingerprint string
	// Type is the algorithm, e.g. ssh-ed25519.
	Type string
}

func (t Target) address() string { return net.JoinHostPort(t.Host, strconv.Itoa(t.Port)) }

// handshake connects and performs the SSH handshake with config.
func handshake(ctx context.Context, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	sshConn, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if !stop() {
		err = errors.Join(ctx.Err(), err)
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return ssh.NewClient(sshConn, channels, requests), nil
}

var errHostKeySeen = errors.New("host key seen")

// probeHostKey asks a server for its host key without logging in.
func probeHostKey(ctx context.Context, t Target) (HostKey, error) {
	var seen HostKey
	client, err := handshake(ctx, t.address(), &ssh.ClientConfig{
		User:              t.User,
		HostKeyAlgorithms: hostKeyAlgorithms,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen = HostKey{Fingerprint: ssh.FingerprintSHA256(key), Type: key.Type()}
			return errHostKeySeen
		},
	})
	if err == nil {
		_ = client.Close()
	}
	if seen.Fingerprint == "" {
		return seen, err
	}
	return seen, nil
}

func (l Login) methods() ([]ssh.AuthMethod, error) {
	if l.PrivateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(l.PrivateKey))
		if err != nil {
			return nil, invalid("target.private_key")
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	}
	if l.Password == "" {
		return nil, refuse(CodeConflict, i18n.ErrBackupLogin)
	}
	// Some servers ask for the password as a question instead.
	answer := func(_, _ string, questions []string, _ []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range answers {
			answers[i] = l.Password
		}
		return answers, nil
	}
	return []ssh.AuthMethod{ssh.Password(l.Password), ssh.KeyboardInteractive(answer)}, nil
}

// session is a logged in SFTP connection to a server with the confirmed host key.
func session(ctx context.Context, t Target) (*ssh.Client, *sftp.Client, error) {
	methods, err := t.Login.methods()
	if err != nil {
		return nil, nil, err
	}
	var wrong *Error
	conn, err := handshake(ctx, t.address(), &ssh.ClientConfig{
		User:              t.User,
		Auth:              methods,
		HostKeyAlgorithms: hostKeyAlgorithms,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if got := ssh.FingerprintSHA256(key); got != t.HostKey {
				wrong = refuse(CodeConflict, i18n.ErrBackupHostKeyChanged, got, key.Type(), t.HostKey)
				return wrong
			}
			return nil
		},
	})
	if wrong != nil {
		return nil, nil, wrong
	}
	if err != nil {
		return nil, nil, err
	}
	// Without concurrent writes every 32 KB wait for an answer. What is
	// written is read back anyway.
	client, err := sftp.NewClient(conn, sftp.UseConcurrentWrites(true))
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, client, nil
}

// remote is a target on a server reached by SFTP.
type remote struct {
	conn   *ssh.Client
	client *sftp.Client
	base   string
}

// openSFTP opens the base directory of an SFTP target. With create it is made
// if it is missing.
func openSFTP(ctx context.Context, target Target, create bool) (files, error) {
	t := &timed{limit: ioTimeout}
	inner, err := within(t, t.limit, func() (files, error) { return dialRemote(ctx, target, create) })
	if err != nil {
		return nil, err
	}
	t.inner = inner
	return t, nil
}

func dialRemote(ctx context.Context, t Target, create bool) (files, error) {
	conn, client, err := session(ctx, t)
	if err != nil {
		return nil, err
	}
	r := &remote{conn: conn, client: client, base: path.Join(t.Path, baseDir)}
	info, err := client.Stat(r.base)
	switch {
	case errors.Is(err, fs.ErrNotExist) && create:
		if err = client.MkdirAll(r.base); err == nil {
			// Not every server lets the mode be set.
			_ = client.Chmod(r.base, 0o700)
		}
	case err == nil && !info.IsDir():
		err = &fs.PathError{Op: "open", Path: r.base, Err: errors.New("not a directory")}
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return r, nil
}

func (r *remote) name(name string) string { return path.Join(r.base, name) }

type remoteWriter struct {
	*bufio.Writer
	file *sftp.File
	sync bool
}

// Close makes sure the content is on the disk before the file gets its name,
// as far as the server can do that.
func (w remoteWriter) Close() error {
	err := w.Flush()
	if err == nil && w.sync {
		err = w.file.Sync()
	}
	return errors.Join(err, w.file.Close())
}

func (r *remote) create(name string) (io.WriteCloser, error) {
	file, err := r.client.OpenFile(r.name(name), os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return nil, err
	}
	_, sync := r.client.HasExtension("fsync@openssh.com")
	return remoteWriter{Writer: bufio.NewWriterSize(file, chunk), file: file, sync: sync}, nil
}

type remoteReader struct {
	*bufio.Reader
	io.Closer
}

// open reads ahead in large pieces, which the client fetches side by side.
func (r *remote) open(name string) (io.ReadCloser, error) {
	file, err := r.client.Open(r.name(name))
	if err != nil {
		return nil, err
	}
	return remoteReader{Reader: bufio.NewReaderSize(file, chunk), Closer: file}, nil
}

func (r *remote) rename(from, to string) error {
	from, to = r.name(from), r.name(to)
	if _, ok := r.client.HasExtension("posix-rename@openssh.com"); ok {
		return r.client.PosixRename(from, to)
	}
	// The plain rename does not replace a file.
	err := r.client.Rename(from, to)
	if err == nil {
		return nil
	}
	if _, statErr := r.client.Lstat(to); statErr != nil {
		return err
	}
	if err := r.client.Remove(to); err != nil {
		return err
	}
	return r.client.Rename(from, to)
}

func (r *remote) remove(name string) error { return r.client.Remove(r.name(name)) }

// list must fail rather than return a part of a directory: what looks
// incomplete is deleted.
func (r *remote) list(dir string) ([]entry, error) {
	found, err := r.client.ReadDir(r.name(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []entry
	for _, info := range found {
		entries = append(entries, entry{name: info.Name(), dir: info.IsDir(), size: info.Size()})
	}
	return entries, nil
}

func (r *remote) mkdirAll(dir string) error {
	if dir == "" {
		return nil
	}
	return r.client.MkdirAll(r.name(dir))
}

// Close ends the connection, which also releases a call that hangs on it.
func (r *remote) Close() error { return r.conn.Close() }

// probeSFTP writes into the closest existing directory of a target that is not
// made yet.
func probeSFTP(ctx context.Context, t Target) error {
	conn, client, err := session(ctx, t)
	if err != nil {
		return err
	}
	defer conn.Close()
	// A hanging server is let go when the request gives up.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	dir := path.Join(t.Path, baseDir)
	for dir != "." && dir != "/" {
		dir = path.Dir(dir)
		info, err := client.Stat(dir)
		if err == nil && info.IsDir() {
			break
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	name := path.Join(dir, partPrefix+uuid.NewString())
	file, err := client.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	_, err = file.Write([]byte("test"))
	return errors.Join(err, file.Close(), client.Remove(name))
}
