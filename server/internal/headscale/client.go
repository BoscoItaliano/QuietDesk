// Package headscale implements the Headscale v0.29 management REST operations.
package headscale

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrPolicyMissing = errors.New("Headscale policy is not configured")

type ResponseError struct {
	Operation string
	Status    int
}

func (e *ResponseError) Error() string {
	return fmt.Sprintf("Headscale %s returned HTTP %d", e.Operation, e.Status)
}

func IsNotFound(err error) bool {
	var status *ResponseError
	return errors.As(err, &status) && status.Status == http.StatusNotFound
}

type Client struct {
	base   string
	key    string
	client *http.Client
}

var transport = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func Origin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || len(raw) > 2048 {
		return "", errors.New("invalid Headscale URL")
	}
	u.Host = strings.ToLower(u.Host)
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// New takes a validated management URL and its bearer credential.
func New(base, key string) Client { return Client{base: base, key: key} }

// NewWithHTTP uses a caller-provided HTTP client for management requests.
func NewWithHTTP(base, key string, client *http.Client) Client {
	return Client{base: base, key: key, client: client}
}

type requestError struct {
	message string
	cause   error
}

func (e *requestError) Error() string { return e.message }
func (e *requestError) Unwrap() error { return e.cause }

type User struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Node struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	User        *User    `json:"user"`
	IPAddresses []string `json:"ipAddresses"`
}

type Key struct {
	ID         string    `json:"id"`
	Key        string    `json:"key"`
	Expiration time.Time `json:"expiration"`
	Reusable   bool      `json:"reusable"`
	Ephemeral  bool      `json:"ephemeral"`
}

type Policy struct {
	Text      string     `json:"policy"`
	UpdatedAt *time.Time `json:"updatedAt"`
}

func (c Client) Version(ctx context.Context) (string, error) {
	var reply struct{ Version string }
	err := c.do(ctx, http.MethodGet, "/version", nil, &reply, false)
	return reply.Version, err
}

func SupportedVersion(version string) bool {
	v := strings.TrimPrefix(version, "v")
	v, _, _ = strings.Cut(v, "+")
	main, prerelease, _ := strings.Cut(v, "-")
	parts := strings.Split(main, ".")
	if len(parts) != 3 {
		return false
	}
	var nums [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || strconv.Itoa(n) != part {
			return false
		}
		nums[i] = n
	}
	return nums[0] > 0 || nums[1] > 29 || (nums[1] == 29 && (nums[2] > 8 || (nums[2] == 8 && prerelease == "")))
}

func ValidID(s string) bool {
	id, err := strconv.ParseUint(s, 10, 64)
	return err == nil && id != 0 && strconv.FormatUint(id, 10) == s
}

func (c Client) Users(ctx context.Context, name string) ([]User, error) {
	var reply struct{ Users []User }
	err := c.do(ctx, http.MethodGet, "/api/v1/user?"+url.Values{"name": {name}}.Encode(), nil, &reply, true)
	return reply.Users, err
}

func (c Client) CreateUser(ctx context.Context, name string) (User, error) {
	var reply struct{ User User }
	err := c.do(ctx, http.MethodPost, "/api/v1/user", map[string]string{"name": name}, &reply, true)
	return reply.User, err
}

func (c Client) DeleteUser(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/user/"+url.PathEscape(id), nil, nil, true)
}

func (c Client) CreateKey(ctx context.Context, userID string, expiry time.Time) (Key, error) {
	var reply struct {
		Key struct {
			Key
			Expiration json.RawMessage `json:"expiration"`
		} `json:"preAuthKey"`
	}
	body := struct {
		User       string    `json:"user"`
		Reusable   bool      `json:"reusable"`
		Ephemeral  bool      `json:"ephemeral"`
		Expiration time.Time `json:"expiration"`
	}{User: userID, Expiration: expiry.UTC()}
	err := c.do(ctx, http.MethodPost, "/api/v1/preauthkey", body, &reply, true)
	key := reply.Key.Key
	// Retain the provider ID for cleanup even if the expiration cannot be decoded.
	if err == nil && len(reply.Key.Expiration) > 0 && json.Unmarshal(reply.Key.Expiration, &key.Expiration) != nil {
		err = errors.New("invalid Headscale JSON response")
	}
	if err == nil && (!ValidID(key.ID) || key.Key == "" || len(key.Key) > 512 ||
		!key.Expiration.Equal(expiry) || key.Reusable || key.Ephemeral) {
		err = errors.New("Headscale returned an invalid enrollment key")
	}
	return key, err
}

func (c Client) DeleteKey(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/preauthkey?"+url.Values{"id": {id}}.Encode(), nil, nil, true)
}

func (c Client) Nodes(ctx context.Context, user string) ([]Node, error) {
	path := "/api/v1/node"
	if user != "" {
		path += "?" + url.Values{"user": {user}}.Encode()
	}
	var reply struct{ Nodes []Node }
	err := c.do(ctx, http.MethodGet, path, nil, &reply, true)
	return reply.Nodes, err
}

func (c Client) DeleteNode(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/node/"+url.PathEscape(id), nil, nil, true)
}

func (c Client) Policy(ctx context.Context) (Policy, error) {
	var reply Policy
	err := c.do(ctx, http.MethodGet, "/api/v1/policy", nil, &reply, true)
	return reply, err
}

func (c Client) PutPolicy(ctx context.Context, text string) error {
	var reply Policy
	if err := c.do(ctx, http.MethodPut, "/api/v1/policy", struct {
		Text string `json:"policy"`
	}{text}, &reply, true); err != nil {
		return err
	}
	if reply.Text != text || reply.UpdatedAt == nil {
		return errors.New("Headscale returned a different policy")
	}
	current, err := c.Policy(ctx)
	if err == nil && (current.Text != text || current.UpdatedAt == nil) {
		err = errors.New("Headscale policy readback differs from the write")
	}
	return err
}

func (c Client) do(ctx context.Context, method, path string, request, result any, authenticated bool) error {
	var body io.Reader
	if request != nil {
		payload, err := json.Marshal(request)
		if err != nil {
			return err
		}
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return errors.New("invalid Headscale request endpoint")
	}
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	if request != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := c.client
	if client == nil {
		client = transport
	}
	operation, _, _ := strings.Cut(path, "?")
	res, err := client.Do(req)
	if err != nil {
		return &requestError{fmt.Sprintf("Headscale %s request failed", operation), err}
	}
	defer res.Body.Close()
	limit := int64(8 << 20)
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return &requestError{"cannot read bounded Headscale response", err}
	}
	if int64(len(raw)) > limit {
		return errors.New("cannot read bounded Headscale response")
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		if method == http.MethodGet && path == "/api/v1/policy" && res.StatusCode == 500 {
			var response struct {
				Code    int
				Message string
			}
			if json.Unmarshal(raw, &response) == nil && response.Code == 2 && response.Message == "loading ACL from database: acl policy not found" {
				return ErrPolicyMissing
			}
		}
		return &ResponseError{Operation: operation, Status: res.StatusCode}
	}
	if result != nil && json.Unmarshal(raw, result) != nil {
		return errors.New("invalid Headscale JSON response")
	}
	return nil
}
