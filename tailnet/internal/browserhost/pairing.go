package browserhost

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
)

const version = "quietdesk-webrtc-1"

var b64 = base64.RawURLEncoding

type config struct {
	Target string `json:"target"`
	Origin string `json:"origin"`
	Signal string `json:"signal"`
	Port   int    `json:"port"`
	TURN   string `json:"turn"`
	User   string `json:"user"`
	Pass   string `json:"pass"`
}

type invitation struct {
	Audio       bool   `json:"audio,omitempty"`
	Target      string `json:"target,omitempty"`
	Version     string `json:"version"`
	Origin      string `json:"origin"`
	Signal      string `json:"signal"`
	Route       string `json:"route"`
	Fingerprint string `json:"fingerprint"`
	Ticket      string `json:"ticket"`
	Expires     int64  `json:"expires"`
}

type contextFields struct {
	Version string `json:"version"`
	Origin  string `json:"origin"`
	Signal  string `json:"signal"`
	Route   string `json:"route"`
	Expires int64  `json:"expires"`
	Offer   string `json:"offer"`
}

type proof struct {
	contextFields
	Answer string `json:"answer"`
	Key    string `json:"key"`
}

func secureURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && !strings.ContainsAny(raw, "\r\n") && u.Hostname() != "" && u.User == nil && u.Fragment == "" &&
		u.RawQuery == "" && !u.ForceQuery && (u.Scheme == "https" ||
		(u.Scheme == "http" && u.Hostname() == "127.0.0.1"))
}

func (c *config) validate() error {
	if !secureURL(c.Origin) || !secureURL(c.Signal) || c.Port < 0 || c.Port > 65535 {
		return errors.New("invalid controller origin or signaling endpoint")
	}
	u, _ := url.Parse(c.Origin)
	if u.Path != "" {
		return errors.New("controller origin must have no path")
	}
	if c.Target != "" {
		signal, _ := url.Parse(c.Signal)
		if !wire.ValidDeviceUUID(c.Target) || signal.Path != wire.BrowserSignalPrefix || c.Origin == signal.Scheme+"://"+signal.Host {
			return errors.New("account signaling requires a separate controller origin")
		}
	}
	if c.TURN != "" && ((!strings.HasPrefix(c.TURN, "turn:") && !strings.HasPrefix(c.TURN, "turns:")) ||
		c.User == "" || c.Pass == "") {
		return errors.New("TURN requires a turn/turns URL and allocation credentials")
	}
	return nil
}

func loadIdentity(dir string) (*ecdsa.PrivateKey, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "host-identity")
	read := func() (*ecdsa.PrivateKey, error) {
		encoded, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return x509.ParseECPrivateKey(encoded)
	}
	if key, err := read(); !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	encoded, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(dir, ".identity-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(encoded)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return nil, err
	}
	if err := os.Link(file.Name(), path); errors.Is(err, os.ErrExist) {
		return read()
	} else if err != nil {
		return nil, err
	}
	return key, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (i invitation) fields(offer string) contextFields {
	return contextFields{i.Version, i.Origin, i.Signal, i.Route, i.Expires, digest([]byte(offer))}
}

func (i invitation) authenticates(offer, tag string) bool {
	sum := hmac.New(sha256.New, []byte(i.Ticket))
	fields := i.fields(offer)
	sum.Write([]byte(strings.Join([]string{fields.Version, fields.Origin, fields.Signal, fields.Route,
		strconv.FormatInt(fields.Expires, 10), fields.Offer}, "\n")))
	received, err := b64.DecodeString(tag)
	return time.Now().Unix() < i.Expires && err == nil && hmac.Equal(received, sum.Sum(nil))
}

func signAnswer(identity *ecdsa.PrivateKey, key string, invitation invitation, offer, answer string) (string, string, error) {
	statement, _ := json.Marshal(proof{invitation.fields(offer), answer, key})
	hash := sha256.Sum256(statement)
	r, s, err := ecdsa.Sign(rand.Reader, identity, hash[:])
	if err != nil {
		return "", "", err
	}
	var raw [64]byte
	r.FillBytes(raw[:32])
	s.FillBytes(raw[32:])
	return b64.EncodeToString(statement), b64.EncodeToString(raw[:]), nil
}
