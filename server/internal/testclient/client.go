package testclient

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

type Client struct {
	BaseURL string
	HTTP    *http.Client
	Device  wire.DeviceRegistration
	Key     ed25519.PrivateKey
	Now     func() time.Time
}

func New(baseURL string, client *http.Client, now func() time.Time) (*Client, error) {
	id, err := auth.NewUUID()
	if err != nil {
		return nil, err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = http.DefaultClient
	}
	if now == nil {
		now = time.Now
	}
	return &Client{BaseURL: baseURL, HTTP: client, Key: private, Now: now,
		Device: wire.DeviceRegistration{UUID: id, Name: "Test device", Platform: "macos",
			Model: "Test", AppVersion: "0.8.0", OSVersion: "14.0",
			SignPub: wire.EncodeB64U(public), Caps: []string{"host", "viewer", "qdax1"}}}, nil
}

func (c *Client) Request(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var payload []byte
	var reader io.Reader
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	headers, err := wire.SignRequest(method, request.URL.RequestURI(), c.Device.UUID, payload, c.Key, c.Now())
	if err != nil {
		return nil, err
	}
	headers.Set(request.Header)
	return request, nil
}

func (c *Client) Do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	request, err := c.Request(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	return c.HTTP.Do(request)
}
