package secret

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

const version = 1

var errCiphertext = errors.New("invalid encrypted server data")

type Cipher struct {
	aead cipher.AEAD
}

func Load(path string) (*Cipher, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open master key file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("master key file must be a regular file with mode 0600")
	}
	encoded, err := io.ReadAll(io.LimitReader(file, 67))
	if err != nil {
		return nil, errors.New("cannot read master key file")
	}
	defer clear(encoded)
	encodedKey := bytes.TrimSuffix(bytes.TrimSuffix(encoded, []byte("\n")), []byte("\r"))
	var key [32]byte
	defer clear(key[:])
	if len(encodedKey) != hex.EncodedLen(len(key)) {
		return nil, errors.New("master key file must contain 64 hexadecimal digits")
	}
	if _, err := hex.Decode(key[:], encodedKey); err != nil {
		return nil, errors.New("master key file must contain 64 hexadecimal digits")
	}
	return New(key)
}

func New(key [32]byte) (*Cipher, error) {
	defer clear(key[:])
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

func (c *Cipher) Seal(plaintext, associatedData []byte) []byte {
	return c.aead.Seal([]byte{version}, nil, plaintext, associatedData)
}

func (c *Cipher) Open(blob, associatedData []byte) ([]byte, error) {
	if len(blob) < 1+c.aead.Overhead() || blob[0] != version {
		return nil, errCiphertext
	}
	plain, err := c.aead.Open(nil, nil, blob[1:], associatedData)
	if err != nil {
		return nil, errCiphertext
	}
	return plain, nil
}
