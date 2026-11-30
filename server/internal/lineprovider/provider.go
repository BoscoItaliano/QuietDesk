// Package lineprovider issues and revokes managed personal-line enrollment keys.
package lineprovider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"

	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/outbound"
)

const keyLifetime = 10 * time.Minute

type Config struct {
	Kind         string
	ControlURL   string
	APIKey       string
	User         string
	ClientID     string
	ClientSecret string
	Tags         []string
}

type Lease struct {
	Key       string
	ExpiresAt int64

	kind  string
	id    string
	base  string
	token string
}

// CanRevoke is also true for a partial issue result that retains a usable provider ID.
func (l Lease) CanRevoke() bool { return l.id != "" }

func Issue(ctx context.Context, c Config, allowed []netip.Prefix) (Lease, error) {
	return issue(ctx, c, providerClient(c.Kind, allowed))
}

func Revoke(ctx context.Context, c Config, allowed []netip.Prefix, l Lease) error {
	return revoke(ctx, c, l, providerClient(c.Kind, allowed))
}

func providerClient(kind string, allowed []netip.Prefix) *http.Client {
	if kind == "tailscale" {
		return outbound.NewClient(nil)
	}
	return outbound.NewClient(allowed)
}

func issue(ctx context.Context, c Config, client *http.Client) (Lease, error) {
	switch c.Kind {
	case "headscale":
		return issueHeadscale(ctx, c, client)
	case "tailscale":
		return issueTailscale(ctx, c, client)
	default:
		return Lease{}, errors.New("未知的托管线路提供商")
	}
}

func revoke(ctx context.Context, c Config, l Lease, client *http.Client) error {
	if !l.CanRevoke() || l.kind != c.Kind || (c.Kind == "headscale" && l.base != c.ControlURL) {
		return errors.New("缺少此线路的入网密钥撤销信息")
	}
	switch c.Kind {
	case "headscale":
		if err := headscale.NewWithHTTP(c.ControlURL, c.APIKey, client).DeleteKey(ctx, l.id); err != nil {
			return providerFailure("Headscale 作废入网密钥失败", err)
		}
	case "tailscale":
		if err := tailscaleRequest(ctx, client, http.MethodDelete, tailscaleKeys+"/"+l.id, "", nil, l.token, nil); err != nil {
			return providerFailure("Tailscale 作废入网密钥失败", err)
		}
	default:
		return errors.New("未知的托管线路提供商")
	}
	return nil
}

func issueHeadscale(ctx context.Context, c Config, client *http.Client) (Lease, error) {
	hs := headscale.NewWithHTTP(c.ControlURL, c.APIKey, client)
	users, err := hs.Users(ctx, c.User)
	if err != nil {
		return Lease{}, providerFailure("Headscale 查询用户失败", err)
	}
	if len(users) == 0 {
		return Lease{}, errors.New("Headscale 未找到所配置的用户")
	}
	if len(users) != 1 || users[0].Name != c.User || !headscale.ValidID(users[0].ID) {
		return Lease{}, errors.New("Headscale 返回的用户身份无效或不唯一")
	}
	expiry := time.Now().UTC().Truncate(time.Second).Add(keyLifetime)
	key, err := hs.CreateKey(ctx, users[0].ID, expiry)
	lease := Lease{kind: c.Kind, base: c.ControlURL}
	if err != nil {
		if headscale.ValidID(key.ID) {
			lease.id = key.ID
		}
		return lease, providerFailure("Headscale 签发入网密钥失败", err)
	}
	lease.id = key.ID
	if !printableToken(key.Key) {
		return lease, errors.New("Headscale 返回的入网密钥格式无效")
	}
	lease.Key, lease.ExpiresAt = key.Key, key.Expiration.Unix()
	return lease, nil
}

func printableToken(token string) bool {
	for _, c := range []byte(token) {
		if c < '!' || c > '~' {
			return false
		}
	}
	return true
}

func validToken(token string, max int) bool {
	return token != "" && len(token) <= max && printableToken(token)
}

type responseStatus int

func (s responseStatus) Error() string { return fmt.Sprintf("HTTP %d", s) }

type failure struct {
	message string
	cause   error
}

func (e *failure) Error() string { return e.message }
func (e *failure) Unwrap() error { return e.cause }

func providerFailure(stage string, err error) error {
	var hsStatus *headscale.ResponseError
	var status responseStatus
	var network net.Error
	reason := "提供商请求或响应异常"
	switch {
	case errors.As(err, &hsStatus):
		reason = fmt.Sprintf("提供商返回 HTTP %d", hsStatus.Status)
	case errors.As(err, &status):
		reason = fmt.Sprintf("提供商返回 HTTP %d", status)
	case errors.Is(err, outbound.ErrEndpoint):
		reason = outbound.ErrEndpoint.Error()
	case errors.Is(err, outbound.ErrAddress):
		reason = outbound.ErrAddress.Error()
	case errors.Is(err, outbound.ErrResolution):
		reason = outbound.ErrResolution.Error()
	case errors.Is(err, outbound.ErrResponseLimit):
		reason = outbound.ErrResponseLimit.Error()
	case errors.Is(err, context.Canceled):
		reason = "请求已取消"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		reason = "请求超时"
	}
	return &failure{stage + "：" + reason, err}
}
