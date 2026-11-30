package relay

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

const (
	UsagePath     = "/api/v1/relay/usage"
	UsageWindow   = 5 * time.Minute
	UsageMaxBody  = 128 << 10
	UsageMaxBatch = 256
)

type UsageReport struct {
	Version int           `json:"v"`
	Boot    string        `json:"boot"`
	Records []UsageRecord `json:"records"`
}

type UsageRecord struct {
	UID     string `json:"uid"`
	Device  string `json:"dev"`
	Target  string `json:"tgt"`
	Day     int64  `json:"day"`
	TCP     int64  `json:"tcp"`
	UDP     int64  `json:"udp"`
	Seconds int64  `json:"seconds"`
}

type UsageAuth struct {
	Node  string
	Time  int64
	Nonce string
	mac   []byte
}

var ErrUsageFormat = errors.New("invalid relay usage envelope")

func ValidUsageID(value string) bool {
	if len(value) != ticketB64.EncodedLen(16) {
		return false
	}
	data, ok := decodeTicketB64(value)
	return ok && len(data) == 16
}

func NewUsageID() (string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	return ticketB64.EncodeToString(nonce[:]), nil
}

func UsageDay(now time.Time) int64 { return now.Unix() / 86400 }

func ReadUsageAuth(headers http.Header) (UsageAuth, error) {
	single := func(name string) string {
		if values := headers.Values(name); len(values) == 1 {
			return values[0]
		}
		return ""
	}
	node, nonce := single("X-QD-Relay-Node"), single("X-QD-Relay-Nonce")
	rawTime := single("X-QD-Relay-Time")
	at, err := strconv.ParseInt(rawTime, 10, 64)
	rawMAC := single("X-QD-Relay-Auth")
	if len(rawMAC) != ticketB64.EncodedLen(sha256.Size) {
		return UsageAuth{}, ErrUsageFormat
	}
	mac, ok := decodeTicketB64(rawMAC)
	if err != nil || strconv.FormatInt(at, 10) != rawTime || !ok || len(mac) != sha256.Size ||
		!ticketNodePattern.MatchString(node) || !ValidUsageID(nonce) {
		return UsageAuth{}, ErrUsageFormat
	}
	return UsageAuth{Node: node, Time: at, Nonce: nonce, mac: mac}, nil
}

func (a UsageAuth) ValidAt(now time.Time) bool {
	return a.Time >= now.Add(-UsageWindow).Unix() && a.Time <= now.Add(UsageWindow).Unix()
}

func (a UsageAuth) Verify(key, body []byte) bool {
	return hmac.Equal(a.mac, usageMAC(key, body, a.Node, strconv.FormatInt(a.Time, 10), a.Nonce))
}

func usageMAC(key, body []byte, node, at, nonce string) []byte {
	digest := sha256.Sum256(body)
	h := hmac.New(sha256.New, key)
	h.Write([]byte("QuietDesk relay usage v1\n" + node + "\n" + at + "\n" + nonce + "\n" + hex.EncodeToString(digest[:])))
	return h.Sum(nil)
}

func signUsage(headers http.Header, key, body []byte, node string, now time.Time) error {
	nonce, err := NewUsageID()
	if err != nil {
		return err
	}
	at := strconv.FormatInt(now.Unix(), 10)
	headers.Set("X-QD-Relay-Node", node)
	headers.Set("X-QD-Relay-Time", at)
	headers.Set("X-QD-Relay-Nonce", nonce)
	headers.Set("X-QD-Relay-Auth", ticketB64.EncodeToString(usageMAC(key, body, node, at, nonce)))
	return nil
}

func DecodeUsageReport(body []byte, auth UsageAuth) (UsageReport, error) {
	var report UsageReport
	if len(body) > UsageMaxBody || json.Unmarshal(body, &report) != nil || report.Version != 1 || !ValidUsageID(report.Boot) ||
		len(report.Records) == 0 || len(report.Records) > UsageMaxBatch {
		return UsageReport{}, ErrUsageFormat
	}
	type identity struct {
		uid string
		day int64
	}
	seen := make(map[identity]bool, len(report.Records))
	for _, row := range report.Records {
		id := identity{row.UID, row.Day}
		if seen[id] || !ValidUsageID(row.UID) || !ticketDevicePattern.MatchString(row.Device) || !ticketDevicePattern.MatchString(row.Target) ||
			row.Day <= 0 || row.Day > auth.Time/86400 || row.TCP < 0 || row.UDP < 0 || row.Seconds < 0 || row.Seconds > 86400 {
			return UsageReport{}, ErrUsageFormat
		}
		seen[id] = true
	}
	return report, nil
}
