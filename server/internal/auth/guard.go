package auth

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"net/http"
	"sync"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

type Actor struct {
	AccountID  string
	DeviceUUID string
	IP         string
}

type verifiedRequest struct {
	Actor Actor
	Body  []byte
}

type actorKey struct{}

func DeviceActor(ctx context.Context) (Actor, bool) {
	request, ok := ctx.Value(actorKey{}).(verifiedRequest)
	return request.Actor, ok
}

func RequestBody(ctx context.Context) []byte {
	request, _ := ctx.Value(actorKey{}).(verifiedRequest)
	return request.Body
}

type nonceKey struct {
	device string
	nonce  string
}

type nonceWindow struct {
	nonces   map[nonceKey]time.Time
	trimAt   time.Time
	capacity int
}

type Guard struct {
	DB      *sql.DB
	Clock   clock.Clock
	Limiter *ratelimit.Limiter
	Proxy   httpx.ProxyPolicy

	mu         sync.Mutex
	bootstrap  nonceWindow
	registered nonceWindow
}

func NewGuard(db *sql.DB, c clock.Clock, limits *ratelimit.Limiter, proxy httpx.ProxyPolicy) *Guard {
	return &Guard{DB: db, Clock: c, Limiter: limits, Proxy: proxy,
		bootstrap:  nonceWindow{nonces: map[nonceKey]time.Time{}, capacity: 32768},
		registered: nonceWindow{nonces: map[nonceKey]time.Time{}, capacity: 131072}}
}

func (g *Guard) IP(r *http.Request) string { return g.Proxy.SourceIP(r).String() }

func (g *Guard) VerifyBootstrap(r *http.Request, body []byte, device string, key ed25519.PublicKey) error {
	headers, err := wire.ReadRequestHeaders(r.Header)
	if err != nil || headers.Device != device {
		return badSignature()
	}
	now := g.Clock.Now()
	if err := verifySignature(r, body, headers, key, now); err != nil {
		return err
	}
	return g.admitNonce(headers, now, &g.bootstrap, nil)
}

func badSignature() error { return Reject(wire.CodeBadSignature, "请求签名无效") }
func revoked() error      { return Reject(wire.CodeDeviceRevoked, "设备已被移除") }

func verifySignature(r *http.Request, body []byte, headers wire.RequestHeaders, key ed25519.PublicKey, now time.Time) error {
	switch err := wire.VerifyRequest(r.Method, r.RequestURI, body, headers, key, now); {
	case errors.Is(err, wire.ErrClockSkew):
		serverTime := now.Unix()
		return Failure{wire.ErrorResponse{
			Error:      wire.APIError{Code: wire.CodeClockSkew, Message: "设备时间与服务器时间不同步"},
			ServerTime: &serverTime,
		}}
	case err != nil:
		return badSignature()
	}
	return nil
}

func (g *Guard) admitNonce(headers wire.RequestHeaders, now time.Time, window *nonceWindow, admit func() error) error {
	key := nonceKey{headers.Device, headers.Nonce}
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Before(g.registered.nonces[key]) || now.Before(g.bootstrap.nonces[key]) {
		return badSignature()
	}
	if !now.Before(window.trimAt) {
		for nonce, until := range window.nonces {
			if !now.Before(until) {
				delete(window.nonces, nonce)
			}
		}
		window.trimAt = now.Add(30 * time.Second)
	}
	if len(window.nonces) >= window.capacity {
		return Reject(wire.CodeUnavailable, "服务暂不可用")
	}
	if admit != nil {
		if err := admit(); err != nil {
			return err
		}
	}
	window.nonces[key] = now.Add(wire.RequestNonceLifetime)
	return nil
}

func (g *Guard) authenticate(r *http.Request) (verifiedRequest, error) {
	var verified verifiedRequest
	if r.ContentLength != 0 || r.Header.Get("Content-Type") != "" {
		var err error
		verified.Body, err = httpx.ReadBody(r)
		if err != nil {
			return verified, Reject(wire.CodeBadRequest, "请求格式无效")
		}
	}
	headers, err := wire.ReadRequestHeaders(r.Header)
	if err != nil || !wire.ValidDeviceUUID(headers.Device) {
		return verified, badSignature()
	}
	var key []byte
	var deviceStatus, accountStatus string
	err = g.DB.QueryRowContext(r.Context(), `SELECT d.account_id, d.sign_pub, d.status, a.status
		FROM devices d JOIN accounts a ON a.id=d.account_id WHERE d.uuid=?`,
		headers.Device).Scan(&verified.Actor.AccountID, &key, &deviceStatus, &accountStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return verified, revoked()
	}
	if err != nil {
		return verified, err
	}
	now := g.Clock.Now()
	if err := verifySignature(r, verified.Body, headers, key, now); err != nil {
		return verified, err
	}
	if err := checkStatus(deviceStatus, accountStatus); err != nil {
		return verified, err
	}
	settings, err := config.Read(r.Context(), g.DB)
	if err != nil {
		return verified, err
	}
	if err := g.admitNonce(headers, now, &g.registered, func() error {
		if delay := g.Limiter.Allow(ratelimit.Key{Scope: "device-api", Value: headers.Device}, settings.Limits.DeviceAPI); delay > 0 {
			return Limited(delay)
		}
		return nil
	}); err != nil {
		return verified, err
	}
	verified.Actor.DeviceUUID, verified.Actor.IP = headers.Device, g.IP(r)
	return verified, nil
}

func (g *Guard) Device(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verified, err := g.authenticate(r)
		if err != nil {
			if !Reply(w, err) {
				httpx.Error(w, wire.CodeUnavailable, "服务暂不可用")
			}
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, verified)))
	})
}

// RequireActive runs within a write transaction to catch a concurrent revoke or account switch.
func RequireActive(ctx context.Context, db store.DBTX, actor Actor) error {
	var deviceStatus, accountStatus string
	err := db.QueryRowContext(ctx, `SELECT d.status, a.status
		FROM devices d JOIN accounts a ON a.id=d.account_id
		WHERE d.uuid=? AND d.account_id=?`, actor.DeviceUUID, actor.AccountID).Scan(&deviceStatus, &accountStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return revoked()
	}
	if err != nil {
		return err
	}
	return checkStatus(deviceStatus, accountStatus)
}

func checkStatus(device, account string) error {
	if device != "active" {
		return revoked()
	}
	if account == "disabled" {
		return Reject(wire.CodeAccountDisabled, "账号已停用")
	}
	if account != "active" {
		return Reject(wire.CodeEmailUnverified, "请先验证邮箱")
	}
	return nil
}
