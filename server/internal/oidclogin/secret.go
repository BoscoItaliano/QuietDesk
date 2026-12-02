package oidclogin

import (
	"errors"
	"io"
	"os"
	"strings"
)

func readClientSecret(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open OIDC client secret file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("OIDC client secret file must be private")
	}
	value, err := io.ReadAll(io.LimitReader(file, 4097))
	secret := strings.TrimSpace(string(value))
	if err != nil || len(value) > 4096 || secret == "" {
		return "", errors.New("invalid OIDC client secret file")
	}
	return secret, nil
}
