package lineprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	tailscaleAPI  = "https://api.tailscale.com/api/v2"
	tailscaleKeys = "/tailnet/-/keys"
)

type deviceCreate struct {
	Reusable      bool     `json:"reusable"`
	Ephemeral     bool     `json:"ephemeral"`
	Preauthorized bool     `json:"preauthorized"`
	Tags          []string `json:"tags"`
}

type keyCapabilities struct {
	Devices struct {
		Create deviceCreate `json:"create"`
	} `json:"devices"`
}

func issueTailscale(ctx context.Context, c Config, client *http.Client) (Lease, error) {
	var auth struct {
		Token string `json:"access_token"`
		Type  string `json:"token_type"`
	}
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"scope":         {"auth_keys"},
	}
	if err := tailscaleRequest(ctx, client, http.MethodPost, "/oauth/token", "application/x-www-form-urlencoded",
		strings.NewReader(form.Encode()), "", &auth); err != nil {
		return Lease{}, providerFailure("Tailscale OAuth 认证失败", err)
	}
	if !strings.EqualFold(auth.Type, "Bearer") || !validToken(auth.Token, 4096) {
		return Lease{}, errors.New("Tailscale 返回的 OAuth 访问令牌格式无效")
	}

	var request struct {
		Capabilities  keyCapabilities `json:"capabilities"`
		ExpirySeconds int64           `json:"expirySeconds"`
	}
	request.Capabilities.Devices.Create = deviceCreate{Preauthorized: true, Tags: c.Tags}
	request.ExpirySeconds = int64(keyLifetime / time.Second)
	payload, err := json.Marshal(request)
	if err != nil {
		return Lease{}, errors.New("无法构造 Tailscale 入网密钥请求")
	}
	var reply struct {
		ID           string           `json:"id"`
		Key          string           `json:"key"`
		Type         string           `json:"keyType"`
		Created      string           `json:"created"`
		Expires      string           `json:"expires"`
		Capabilities *keyCapabilities `json:"capabilities"`
	}
	err = tailscaleRequest(ctx, client, http.MethodPost, tailscaleKeys, "application/json", bytes.NewReader(payload), auth.Token, &reply)
	lease := Lease{kind: c.Kind, token: auth.Token}
	if validKeyID(reply.ID) {
		lease.id = reply.ID
	}
	if err != nil {
		return lease, providerFailure("Tailscale 签发入网密钥失败", err)
	}
	now := time.Now().UTC()
	expires, expiryErr := time.Parse(time.RFC3339, reply.Expires)
	created, createdErr := time.Parse(time.RFC3339, reply.Created)
	if !lease.CanRevoke() || !validToken(reply.Key, 512) || !strings.HasPrefix(reply.Key, "tskey-auth-") ||
		(reply.Type != "" && reply.Type != "auth") ||
		expiryErr != nil || !expires.After(now) || expires.Unix() > now.Add(keyLifetime).Unix() ||
		(reply.Created != "" && (createdErr != nil || !expires.After(created) || expires.Sub(created) > keyLifetime)) {
		return lease, errors.New("Tailscale 签发结果中的入网密钥格式或有效期无效")
	}
	if reply.Capabilities != nil {
		actual, expected := reply.Capabilities.Devices.Create, request.Capabilities.Devices.Create
		if actual.Reusable || actual.Ephemeral || !actual.Preauthorized || !equalTags(actual.Tags, expected.Tags) {
			return lease, errors.New("Tailscale 签发的入网密钥权限与请求不一致")
		}
	}
	lease.Key, lease.ExpiresAt = reply.Key, expires.Unix()
	return lease, nil
}

func equalTags(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func validKeyID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range []byte(id) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func tailscaleRequest(ctx context.Context, client *http.Client, method, path, contentType string, body io.Reader, token string, reply any) error {
	req, err := http.NewRequestWithContext(ctx, method, tailscaleAPI+path, body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return responseStatus(res.StatusCode)
	}
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if reply != nil {
		return json.Unmarshal(raw, reply)
	}
	return nil
}
