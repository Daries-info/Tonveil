package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"sync"

	"filippo.io/age"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// wrapping allows one passphrase derivation at a time: each needs a lot of
// memory on purpose.
var wrapping sync.Mutex

// keyID names a key pair on the target.
func keyID(public string) string {
	sum := sha256.Sum256([]byte(public))
	return hex.EncodeToString(sum[:8])
}

// wrap protects a private key with a passphrase.
func wrap(identity *age.X25519Identity, passphrase string, work int) ([]byte, error) {
	wrapping.Lock()
	defer wrapping.Unlock()
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, err
	}
	if work > 0 {
		recipient.SetWorkFactor(work)
	}
	var out bytes.Buffer
	w, err := age.Encrypt(&out, recipient)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(w, identity.String()); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

var errPassphrase = refuse(CodeInvalid, i18n.ErrBackupWrongPassphrase)

// unwrap opens a private key with its passphrase.
func unwrap(wrapped []byte, passphrase string) (*age.X25519Identity, error) {
	wrapping.Lock()
	defer wrapping.Unlock()
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, errPassphrase
	}
	r, err := age.Decrypt(bytes.NewReader(wrapped), identity)
	if err != nil {
		return nil, errPassphrase
	}
	secret, err := io.ReadAll(r)
	if err != nil {
		return nil, errPassphrase
	}
	return age.ParseX25519Identity(string(secret))
}

// emergency reads an emergency key, which is the private key itself.
func emergency(key, public string) (*age.X25519Identity, error) {
	identity, err := age.ParseX25519Identity(strings.ToUpper(strings.TrimSpace(key)))
	if err != nil || (public != "" && identity.Recipient().String() != public) {
		return nil, errPassphrase
	}
	return identity, nil
}

type plain struct{ io.Writer }

func (plain) Close() error { return nil }

// seal encrypts what is written for the recipient; nil passes it through.
// Close ends the encryption, not w.
func seal(w io.Writer, recipient *age.X25519Recipient) (io.WriteCloser, error) {
	if recipient == nil {
		return plain{w}, nil
	}
	return age.Encrypt(w, recipient)
}

// unseal reads what seal wrote.
func unseal(r io.Reader, identity *age.X25519Identity) (io.Reader, error) {
	if identity == nil {
		return r, nil
	}
	return age.Decrypt(r, identity)
}
