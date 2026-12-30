package hubsync

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"

	"github.com/coder/agentapi/lib/instanceapi"
)

// Request is the body of a sync request; Nonce makes each one different.
type Request struct {
	Nonce string `json:"nonce"`
	// Machine is the machine whose key signs the request (its hostname),
	// so the hub checks it with that key alone; Tendyard 5.24 and older
	// send none.
	Machine string `json:"machine,omitempty"`
}

// Response is the answer to a sync request, sealed with the secret that
// signed the request (Seal), so that it doesn't cross a network in the
// clear when the hub is reached over plain HTTP. Nonce and Proof
// authenticate Sealed for this request.
type Response struct {
	Sealed string `json:"sealed"`
	Nonce  string `json:"nonce,omitempty"`
	Proof  string `json:"proof,omitempty"`
}

// Answer is the hub's answer to a request with nonce, signed with secret:
// plain, sealed for info, with its proof.
func Answer(secret, info, nonce string, plain []byte) (Response, error) {
	sealed, err := Seal(secret, info, plain)
	if err != nil {
		return Response{}, err
	}
	return Response{Sealed: sealed, Nonce: nonce, Proof: instanceapi.Sign(secret, nonce, []byte(sealed))}, nil
}

// check returns why r doesn't answer the request with nonce, signed with
// secret.
func (r Response) check(secret, nonce string) error {
	switch {
	case r.Nonce == "" || r.Proof == "":
		return errors.New("the hub's answer has no sync proof; upgrade the hub")
	case r.Nonce != nonce:
		return errors.New("the hub's answer is for a different sync request")
	case !hmac.Equal([]byte(r.Proof), []byte(instanceapi.Sign(secret, nonce, []byte(r.Sealed)))):
		return errors.New("the hub's answer has an invalid sync proof")
	}
	return nil
}

// Open returns what r has sealed, once r proves to answer the request with
// nonce, signed with secret.
func (r Response) Open(secret, info, nonce string) ([]byte, error) {
	if err := r.check(secret, nonce); err != nil {
		return nil, err
	}
	return Open(secret, info, r.Sealed)
}

// Seal encrypts plain with a key derived from secret for info
// (AES-256-GCM).
func Seal(secret, info string, plain []byte) (string, error) {
	aead, err := newAEAD(secret, info)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, nil)), nil
}

// Open decrypts what Seal sealed with secret for info.
func Open(secret, info, sealed string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	aead, err := newAEAD(secret, info)
	if err != nil {
		return nil, err
	}
	if len(data) < aead.NonceSize() {
		return nil, errors.New("the sealed answer is too short")
	}
	plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], nil)
	if err != nil {
		return nil, errors.New("the hub's answer isn't sealed with this secret")
	}
	return plain, nil
}

func newAEAD(secret, info string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, info, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
