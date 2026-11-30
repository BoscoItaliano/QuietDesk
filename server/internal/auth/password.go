package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	passwordMemory = 64 * 1024
	passwordTime   = 2
	passwordLanes  = 1
	passwordPrefix = "$argon2id$v=19$m=65536,t=2,p=1$"
)

var ErrPasswordHash = errors.New("invalid stored password hash")

type Passwords struct {
	slots chan struct{}
}

func NewPasswords() *Passwords {
	// Both public login and registration share a bounded memory budget.
	return &Passwords{slots: make(chan struct{}, 2)}
}

func (p *Passwords) derive(ctx context.Context, password string, salt []byte) ([]byte, error) {
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return argon2.IDKey([]byte(password), salt, passwordTime, passwordMemory, passwordLanes, 32), nil
}

func (p *Passwords) Hash(ctx context.Context, password string) (string, error) {
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", err
	}
	digest, err := p.derive(ctx, password, salt[:])
	if err != nil {
		return "", err
	}
	defer clear(digest)
	return passwordPrefix + base64.RawStdEncoding.EncodeToString(salt[:]) + "$" + base64.RawStdEncoding.EncodeToString(digest), nil
}

func (p *Passwords) Verify(ctx context.Context, hash, password string) (bool, error) {
	if len(password) > 512 {
		return false, nil
	}
	fields, ok := strings.CutPrefix(hash, passwordPrefix)
	saltText, digestText, valid := strings.Cut(fields, "$")
	if !ok || !valid {
		return false, ErrPasswordHash
	}
	encoding := base64.RawStdEncoding.Strict()
	salt, saltErr := encoding.DecodeString(saltText)
	digest, digestErr := encoding.DecodeString(digestText)
	if saltErr != nil || digestErr != nil || len(salt) != 16 || len(digest) != 32 {
		return false, ErrPasswordHash
	}
	defer clear(digest)
	actual, err := p.derive(ctx, password, salt)
	if err != nil {
		return false, err
	}
	defer clear(actual)
	return subtle.ConstantTimeCompare(actual, digest) == 1, nil
}

func (p *Passwords) Simulate(ctx context.Context, password string) error {
	if len(password) > 512 {
		return nil
	}
	hash, err := p.derive(ctx, password, make([]byte, 16))
	clear(hash)
	return err
}
