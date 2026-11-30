package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
)

func loadMetricsToken(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open metrics token file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("metrics token must be a regular file with mode 0600")
	}
	content, err := io.ReadAll(io.LimitReader(file, 259))
	if err != nil {
		return nil, errors.New("cannot read metrics token file")
	}
	defer clear(content)
	token := bytes.TrimSuffix(bytes.TrimSuffix(content, []byte("\n")), []byte("\r"))
	if len(token) < 32 || len(token) > 256 || bytes.ContainsFunc(token, func(r rune) bool { return r < 33 || r > 126 }) {
		return nil, errors.New("metrics token must contain 32 to 256 printable ASCII characters")
	}
	digest := sha256.Sum256(token)
	return digest[:], nil
}
