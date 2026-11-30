package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type usageReporter struct {
	node   string
	url    string
	key    []byte
	boot   string
	client *http.Client
}

func newUsageReporter(cfg Config) (*usageReporter, error) {
	if cfg.UsageURL == "" && len(cfg.UsageKey) == 0 {
		return nil, nil
	}
	u, err := url.Parse(cfg.UsageURL)
	if err != nil || len(cfg.UsageURL) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.EscapedPath() != UsagePath || u.RawQuery != "" || u.ForceQuery || strings.ContainsRune(cfg.UsageURL, '#') ||
		len(cfg.UsageKey) != 32 || len(cfg.TicketKeys) == 0 {
		return nil, errors.New("usage reporting requires an HTTPS usage URL, a 32-byte private key and ticket configuration")
	}
	boot, err := NewUsageID()
	if err != nil {
		return nil, err
	}
	client := cfg.usageClient
	if client == nil {
		client = &http.Client{
			Timeout:   5 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &usageReporter{cfg.NodeID, cfg.UsageURL, bytes.Clone(cfg.UsageKey), boot, client}, nil
}

func (r *usageReporter) run(ctx context.Context, book *meterBook) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			report, cancel := context.WithTimeout(ctx, 50*time.Second)
			_ = r.report(report, book)
			cancel()
		}
	}
}

func (r *usageReporter) report(ctx context.Context, book *meterBook) error {
	now := time.Now()
	pending := book.snapshot(now)
	for len(pending) != 0 {
		batch := pending[:min(len(pending), UsageMaxBatch)]
		payload := UsageReport{Version: 1, Boot: r.boot, Records: make([]UsageRecord, 0, len(batch))}
		for _, record := range batch {
			payload.Records = append(payload.Records, record.row)
		}
		if err := r.send(ctx, payload); err != nil {
			return err
		}
		book.acknowledge(batch, now.Unix())
		pending = pending[len(batch):]
	}
	return nil
}

func (r *usageReporter) send(ctx context.Context, report UsageReport) error {
	body, err := json.Marshal(report)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if err := signUsage(request.Header, r.key, body, r.node, time.Now()); err != nil {
		return err
	}
	response, err := r.client.Do(request)
	if err != nil {
		return errors.New("relay usage request failed")
	}
	defer response.Body.Close()
	var ack struct {
		OK bool `json:"ok"`
	}
	reply, err := io.ReadAll(io.LimitReader(response.Body, 1025))
	if response.StatusCode != http.StatusOK || err != nil || len(reply) > 1024 || json.Unmarshal(reply, &ack) != nil || !ack.OK {
		return errors.New("relay usage request was not acknowledged")
	}
	return nil
}
