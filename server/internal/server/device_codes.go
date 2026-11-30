package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

func deviceCodeHash(userCode string) (string, error) {
	normalized, err := wire.NormalizeDeviceCode(userCode)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(hash[:]), nil
}

func (s *Services) deviceCode(w http.ResponseWriter, r *http.Request) {
	var request wire.DeviceCodeRequest
	device, body, err := readBootstrap(r, &request, func() wire.DeviceRegistration { return request.Device })
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	ctx, ip := r.Context(), s.Guard.IP(r)
	settings, err := config.Read(ctx, s.db)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if delay := s.Limiter.Allow(ratelimit.Key{Scope: "device-code-ip", Value: ip}, settings.Limits.DeviceCodeIP); delay > 0 {
		s.reply(w, 0, nil, auth.Limited(delay))
		return
	}
	if err := s.verifyBootstrap(r, body, device); err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if err := s.Devices.CheckClient(ctx, s.db, device.Device); err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if request.POW == nil {
		s.reply(w, 0, nil, s.Proofs.Required(wire.POWDeviceCode, settings.POWDifficulty(wire.POWDeviceCode)))
		return
	}
	if !s.Proofs.Consume(wire.POWDeviceCode, *request.POW) {
		s.reply(w, 0, nil, auth.Reject(wire.CodePOWInvalid, "安全验证已失效，请重试"))
		return
	}
	fingerprint := sha256.Sum256(device.Key)
	if delay := s.Limiter.Allow(ratelimit.Key{Scope: "device-code-key", Value: hex.EncodeToString(fingerprint[:])},
		settings.Limits.DeviceCodeIP); delay > 0 {
		s.reply(w, 0, nil, auth.Limited(delay))
		return
	}
	response, err := s.issueDeviceCode(ctx, device, ip)
	s.reply(w, http.StatusOK, response, err)
}

func (s *Services) issueDeviceCode(ctx context.Context, registration devices.Registration, ip string) (wire.DeviceCodeResponse, error) {
	token, err := auth.RandomToken()
	if err != nil {
		return wire.DeviceCodeResponse{}, err
	}
	digest, err := auth.TokenDigest(token)
	if err != nil {
		return wire.DeviceCodeResponse{}, err
	}
	device, err := json.Marshal(registration.Device)
	if err != nil {
		return wire.DeviceCodeResponse{}, err
	}
	now := s.ring.Clock.Now()
	expiry := now.Add(10 * time.Minute).Unix()
	var code string
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM device_codes WHERE expires_at<=?`, now.Unix()); err != nil {
			return err
		}
		for range 20 {
			var err error
			code, err = wire.GenerateDeviceCode()
			if err != nil {
				return err
			}
			hash, err := deviceCodeHash(code)
			if err != nil {
				return err
			}
			result, err := tx.ExecContext(ctx, `INSERT INTO device_codes(
				user_code,poll_token_hash,device_json,sign_pub,ip,created_at,expires_at)
				VALUES(?,?,?,?,?,?,?) ON CONFLICT(user_code) DO NOTHING`, hash, digest, string(device),
				[]byte(registration.Key), ip, now.Unix(), expiry)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count == 1 {
				return nil
			}
		}
		return errors.New("cannot allocate a unique user code")
	})
	return wire.DeviceCodeResponse{UserCode: code, PollToken: token, ExpiresAt: expiry, Interval: 3}, err
}

func expiredCode() error { return auth.Reject(wire.CodeExpired, "设备码已失效") }
func missingCode() error { return auth.Reject(wire.CodeNotFound, "设备码不存在") }

func (s *Services) pollDeviceCode(w http.ResponseWriter, r *http.Request) {
	body, err := httpx.ReadBody(r)
	var request wire.DeviceCodePollRequest
	if err != nil || httpx.DecodeJSON(body, &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	digest, err := auth.TokenDigest(request.PollToken)
	if err != nil {
		s.reply(w, 0, nil, expiredCode())
		return
	}
	ctx, ip := r.Context(), s.Guard.IP(r)
	settings, err := config.Read(ctx, s.db)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if delay := s.Limiter.Allow(ratelimit.Key{Scope: "device-code-poll", Value: ip}, settings.Limits.DeviceAPI); delay > 0 {
		s.reply(w, 0, nil, auth.Limited(delay))
		return
	}
	var deviceJSON, status string
	var key []byte
	var expiry int64
	err = s.db.QueryRowContext(ctx, `SELECT device_json,sign_pub,status,expires_at FROM device_codes WHERE poll_token_hash=?`, digest).
		Scan(&deviceJSON, &key, &status, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		err = expiredCode()
	}
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	device, err := decodeIdentity([]byte(deviceJSON))
	if err == nil {
		err = s.Guard.VerifyBootstrap(r, body, device.UUID, key)
	}
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if s.ring.Clock.Now().Unix() >= expiry {
		s.reply(w, 0, nil, expiredCode())
		return
	}
	switch status {
	case "pending":
		s.reply(w, http.StatusAccepted, wire.DeviceCodePendingResponse{Status: "pending"}, nil)
		return
	case "denied":
		s.reply(w, 0, nil, auth.Reject(wire.CodeDenied, "设备登录请求已被拒绝"))
		return
	}
	var result deviceRegistrationResult
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var accountID string
		err := tx.QueryRowContext(ctx, `UPDATE device_codes SET status='consumed'
			WHERE poll_token_hash=? AND status='approved' AND expires_at>? RETURNING account_id`,
			digest, s.ring.Clock.Now().Unix()).Scan(&accountID)
		if errors.Is(err, sql.ErrNoRows) {
			return expiredCode()
		}
		if err != nil {
			return err
		}
		account, err := s.Accounts.Active(ctx, tx, accountID)
		if err != nil {
			return err
		}
		result, err = s.registerDevice(ctx, tx, account, devices.Registration{Device: device, Key: key}, ip, true)
		if err != nil {
			return err
		}
		return s.Devices.Audit.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: device.UUID,
			Action: "auth.device_code", Target: accountID, IP: ip})
	})
	s.replyDeviceRegistration(w, r, result, err)
}

func (s *Services) DeviceCodeInfo(ctx context.Context, userCode string) (wire.DeviceCodeInfoResponse, error) {
	code, err := deviceCodeHash(userCode)
	if err != nil {
		return wire.DeviceCodeInfoResponse{}, missingCode()
	}
	var response wire.DeviceCodeInfoResponse
	var deviceJSON string
	err = s.db.QueryRowContext(ctx, `SELECT device_json,ip,created_at FROM device_codes
		WHERE user_code=? AND status='pending' AND expires_at>?`, code, s.ring.Clock.Now().Unix()).
		Scan(&deviceJSON, &response.Device.IP, &response.Device.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return response, missingCode()
	}
	if err != nil {
		return response, err
	}
	device, err := decodeIdentity([]byte(deviceJSON))
	response.Device.Name, response.Device.Platform, response.Device.Model = device.Name, device.Platform, device.Model
	return response, err
}

func (s *Services) deviceCodeInfo(w http.ResponseWriter, r *http.Request) {
	response, err := s.DeviceCodeInfo(r.Context(), r.PathValue("userCode"))
	s.reply(w, http.StatusOK, response, err)
}

func (s *Services) ApproveDeviceCode(ctx context.Context, tx *sql.Tx, actor auth.Actor, userCode string, approve bool) error {
	code, err := deviceCodeHash(userCode)
	if err != nil {
		return missingCode()
	}
	status := "denied"
	if approve {
		status = "approved"
	}
	result, err := tx.ExecContext(ctx, `UPDATE device_codes SET status=?,account_id=?
		WHERE user_code=? AND status='pending' AND expires_at>?`,
		status, actor.AccountID, code, s.ring.Clock.Now().Unix())
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return missingCode()
	}
	if approve {
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		if delay := s.Limiter.Allow(ratelimit.Key{Scope: "device-code-account", Value: actor.AccountID},
			settings.Limits.DeviceCodeIP); delay > 0 {
			return auth.Limited(delay)
		}
	}
	return s.Devices.Audit.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID,
		Action: "auth.device_code." + status, Target: actor.AccountID, IP: actor.IP})
}

func (s *Services) approveDeviceCode(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Approve *bool `json:"approve"`
	}
	if httpx.DecodeJSON(auth.RequestBody(r.Context()), &request) != nil || request.Approve == nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	ctx := r.Context()
	actor, _ := auth.DeviceActor(ctx)
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		return s.ApproveDeviceCode(ctx, tx, actor, r.PathValue("userCode"), *request.Approve)
	})
	s.reply(w, http.StatusOK, wire.OKResponse{OK: true}, err)
}
