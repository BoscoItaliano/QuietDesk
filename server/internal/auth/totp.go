package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const TOTPSecretBytes = 20
const TOTPPeriod = 30

func NewTOTPSecret() (string, error) {
	var secret [TOTPSecretBytes]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	defer clear(secret[:])
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret[:]), nil
}

func DecodeTOTPSecret(secret string) ([]byte, error) {
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil || len(decoded) != TOTPSecretBytes {
		return nil, fmt.Errorf("invalid authenticator secret")
	}
	return decoded, nil
}

func totp(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	h := hmac.New(sha1.New, secret)
	h.Write(counter[:])
	digest := h.Sum(nil)
	offset := digest[len(digest)-1] & 15
	number := (binary.BigEndian.Uint32(digest[offset:offset+4]) & 0x7fffffff) % 1000000
	return fmt.Sprintf("%06d", number)
}

func TOTPAt(secret []byte, now time.Time) string {
	return totp(secret, now.Unix()/TOTPPeriod)
}

func MatchTOTP(secret []byte, code string, now time.Time, previous int64) (int64, bool) {
	if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		return 0, false
	}
	step := now.Unix() / TOTPPeriod
	for _, candidate := range []int64{step, step - 1, step + 1} {
		if candidate > previous && candidate >= 0 && subtle.ConstantTimeCompare([]byte(totp(secret, candidate)), []byte(code)) == 1 {
			return candidate, true
		}
	}
	return 0, false
}

const recoveryAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

func NewRecoveryCodes() ([]string, error) {
	codes := make([]string, 0, 10)
	seen := make(map[string]bool, 10)
	upper := new(big.Int).Lsh(big.NewInt(1), 50)
	for len(codes) < 10 {
		value, err := rand.Int(rand.Reader, upper)
		if err != nil {
			return nil, err
		}
		n := value.Uint64()
		var text [10]byte
		for i := range text {
			text[i] = recoveryAlphabet[n&31]
			n >>= 5
		}
		code := string(text[:])
		if !seen[code] {
			seen[code] = true
			codes = append(codes, code)
		}
	}
	return codes, nil
}
