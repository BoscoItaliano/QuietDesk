package auth

import (
	"crypto/rand"
	"crypto/sha256"

	"quietdesk/account/wire"
)

func RandomToken() (string, error) {
	return wire.GenerateEnrollmentToken()
}

func TokenDigest(token string) ([]byte, error) {
	if len(token) != 43 {
		return nil, wire.ErrFormat
	}
	value, err := wire.DecodeB64U(token)
	if err != nil {
		return nil, err
	}
	defer clear(value)
	digest := sha256.Sum256(value)
	return digest[:], nil
}

func NewUUID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	data[6] = (data[6] & 0x0f) | 0x40
	data[8] = (data[8] & 0x3f) | 0x80
	const digits = "0123456789abcdef"
	var text [36]byte
	pos := 0
	for index, value := range data {
		switch index {
		case 4, 6, 8, 10:
			text[pos] = '-'
			pos++
		}
		text[pos], text[pos+1] = digits[value>>4], digits[value&0x0f]
		pos += 2
	}
	return string(text[:]), nil
}
