package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

const deviceApprovalLifetime = 15 * time.Minute

type deviceRegistrationResult struct {
	login    wire.LoginResponse
	email    string
	platform string
	ip       string
}

func (s *Services) mountDeviceApprovals(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+"/auth/device-approval/poll", s.publicIngress(http.HandlerFunc(s.pollDeviceApproval)))
	mux.Handle("GET "+wire.APIPrefix+"/enroll/approvals", s.Guard.Device(http.HandlerFunc(s.listDeviceApprovals)))
	mux.Handle("POST "+wire.APIPrefix+"/enroll/approvals/{id}", s.Guard.Device(http.HandlerFunc(s.decideDeviceApproval)))
}

func (s *Services) registerDevice(ctx context.Context, tx *sql.Tx, account wire.AccountSummary, input devices.Registration, ip string, approved bool) (deviceRegistrationResult, error) {
	var result deviceRegistrationResult
	settings, err := config.Read(ctx, tx)
	if err != nil {
		return result, err
	}
	var totp, approval bool
	var generation int64
	var email string
	err = tx.QueryRowContext(ctx, `SELECT totp_enabled,device_approval_required,auth_generation,
		CASE WHEN email_verified=1 AND new_device_mail=1 THEN COALESCE(email,'') ELSE '' END
		FROM accounts WHERE id=?`, account.ID).Scan(&totp, &approval, &generation, &email)
	if err != nil {
		return result, err
	}
	if settings.RequireTOTP(account.Role) && !totp {
		return result, auth.Reject(wire.CodeTOTPSetupRequired, "此账号需要先在网页个人中心开启两步验证")
	}
	var currentOwner, currentStatus string
	var currentKey []byte
	err = tx.QueryRowContext(ctx, `SELECT account_id,status,sign_pub FROM devices WHERE uuid=?`, input.Device.UUID).
		Scan(&currentOwner, &currentStatus, &currentKey)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && subtle.ConstantTimeCompare(currentKey, input.Key) != 1 {
		if err := s.Devices.CheckClient(ctx, tx, input.Device); err != nil {
			return result, err
		}
		return result, auth.Reject(wire.CodeDeviceConflict, "设备标识已被其他密钥使用")
	}
	existing := currentOwner == account.ID && currentStatus == "active"
	if !existing && approval && !approved {
		if err := s.Devices.CheckClient(ctx, tx, input.Device); err != nil {
			return result, err
		}
		var other, limit int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(d.uuid),COALESCE(a.max_devices,?)
			FROM accounts a LEFT JOIN devices d ON d.account_id=a.id AND d.status='active' AND d.uuid<>?
			WHERE a.id=? GROUP BY a.id`, config.DefaultMaxDevices, input.Device.UUID, account.ID).Scan(&other, &limit)
		if err != nil {
			return result, err
		}
		if other >= limit {
			return result, auth.Reject(wire.CodeDeviceLimit, "设备数量已达上限，请先移除旧设备")
		}
		if other > 0 {
			result.login.Approval, err = s.requestDeviceApproval(ctx, tx, account.ID, generation, input, ip)
			return result, err
		}
	}
	result.login, err = s.Devices.Register(ctx, tx, account, input, ip)
	if err == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM device_approvals WHERE account_id=? AND device_uuid=?`, account.ID, input.Device.UUID)
	}
	if err == nil && !existing {
		result.email, result.platform, result.ip = email, input.Device.Platform, ip
	}
	return result, err
}

func (s *Services) replyDeviceRegistration(w http.ResponseWriter, r *http.Request, result deviceRegistrationResult, err error) {
	if err == nil && result.login.Approval != nil {
		s.reply(w, http.StatusAccepted, wire.DeviceApprovalPending{Status: "pending", Approval: result.login.Approval}, nil)
		return
	}
	if err == nil && result.email != "" {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if available, mailErr := s.Mail.AvailableIn(ctx, s.db); mailErr == nil && available {
			at := time.Unix(result.login.ServerTime, 0).UTC().Format("2006-01-02 15:04:05 UTC")
			body := fmt.Sprintf("设备：%s\r\n平台：%s\r\n时间：%s\r\n来源 IP：%s", result.login.Device.Name, result.platform, at, result.ip)
			if sendErr := s.Mail.Send(ctx, result.email, mail.NewDevice, body); sendErr != nil && s.logger != nil {
				s.logger.Warn("new device email could not be sent")
			}
		}
	}
	s.reply(w, http.StatusOK, result.login, err)
}

func (s *Services) requestDeviceApproval(ctx context.Context, tx *sql.Tx, accountID string, generation int64, input devices.Registration, ip string) (*wire.DeviceApprovalChallenge, error) {
	token, err := auth.RandomToken()
	if err != nil {
		return nil, err
	}
	digest, err := auth.TokenDigest(token)
	if err != nil {
		return nil, err
	}
	now := s.ring.Clock.Now()
	challenge := &wire.DeviceApprovalChallenge{PollToken: token, Interval: 3}
	// Preserve the decision and deadline across retries from the same device key.
	err = tx.QueryRowContext(ctx, `UPDATE device_approvals SET poll_token_hash=?
		WHERE account_id=? AND device_uuid=? AND auth_generation=? AND sign_pub=? AND expires_at>?
		RETURNING expires_at`, digest, accountID, input.Device.UUID, generation, input.Key, now.Unix()).Scan(&challenge.ExpiresAt)
	if err == nil {
		return challenge, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	id, err := auth.RandomToken()
	if err != nil {
		return nil, err
	}
	deviceJSON, err := json.Marshal(input.Device)
	if err != nil {
		return nil, err
	}
	challenge.ExpiresAt = now.Add(deviceApprovalLifetime).Unix()
	_, err = tx.ExecContext(ctx, `INSERT INTO device_approvals
		(id,account_id,auth_generation,device_uuid,device_json,sign_pub,poll_token_hash,ip,created_at,expires_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id,device_uuid) DO UPDATE SET id=excluded.id,auth_generation=excluded.auth_generation,
		device_json=excluded.device_json,sign_pub=excluded.sign_pub,poll_token_hash=excluded.poll_token_hash,
		ip=excluded.ip,status='pending',created_at=excluded.created_at,expires_at=excluded.expires_at`,
		id, accountID, generation, input.Device.UUID, string(deviceJSON), input.Key, digest, ip, now.Unix(), challenge.ExpiresAt)
	if err != nil {
		return nil, err
	}
	summary := wire.DeviceApprovalSummary{ID: id, Name: input.Device.Name, Platform: input.Device.Platform,
		CreatedAt: now.Unix(), ExpiresAt: challenge.ExpiresAt}
	if err := s.Events.Publish(ctx, tx, events.Notification{Type: wire.EventDeviceApproval, AccountID: accountID,
		ExcludeDevice: input.Device.UUID, Data: summary}); err != nil {
		return nil, err
	}
	return challenge, nil
}

func expiredApproval() error {
	return auth.Reject(wire.CodeExpired, "设备批准请求已过期，请重新登录")
}

type pendingDeviceApproval struct {
	account, deviceJSON, status, ip string
	key                             []byte
}

func (s *Services) approvalByToken(ctx context.Context, db store.DBTX, digest []byte) (pendingDeviceApproval, error) {
	var item pendingDeviceApproval
	err := db.QueryRowContext(ctx, `SELECT p.account_id,p.device_json,p.sign_pub,p.status,p.ip
		FROM device_approvals p JOIN accounts a ON a.id=p.account_id AND a.auth_generation=p.auth_generation
		WHERE p.poll_token_hash=? AND p.expires_at>? AND a.status='active'`, digest, s.ring.Clock.Now().Unix()).
		Scan(&item.account, &item.deviceJSON, &item.key, &item.status, &item.ip)
	if errors.Is(err, sql.ErrNoRows) {
		err = expiredApproval()
	}
	return item, err
}

func (s *Services) pollDeviceApproval(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	body, err := httpx.ReadBody(r)
	var request wire.DeviceApprovalPollRequest
	if err != nil || httpx.DecodeJSON(body, &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	digest, err := auth.TokenDigest(request.PollToken)
	if err != nil {
		s.reply(w, 0, nil, expiredApproval())
		return
	}
	settings, err := config.Read(ctx, s.db)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if delay := s.Limiter.Allow(ratelimit.Key{Scope: "device-approval-poll", Value: s.Guard.IP(r)}, settings.Limits.DeviceAPI); delay > 0 {
		s.reply(w, 0, nil, auth.Limited(delay))
		return
	}
	item, err := s.approvalByToken(ctx, s.db, digest)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	device, err := decodeIdentity([]byte(item.deviceJSON))
	if err == nil {
		err = s.Guard.VerifyBootstrap(r, body, device.UUID, item.key)
	}
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if item.status == "pending" {
		s.reply(w, http.StatusAccepted, wire.DeviceApprovalPending{Status: "pending"}, nil)
		return
	}
	if item.status == "denied" {
		s.reply(w, 0, nil, auth.Reject(wire.CodeDenied, "设备登录请求已被拒绝"))
		return
	}
	var result deviceRegistrationResult
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := s.approvalByToken(ctx, tx, digest)
		if err != nil {
			return err
		}
		if current.status != "approved" || current.account != item.account || subtle.ConstantTimeCompare(current.key, item.key) != 1 {
			return expiredApproval()
		}
		account, err := s.Accounts.Active(ctx, tx, current.account)
		if err != nil {
			return err
		}
		result, err = s.registerDevice(ctx, tx, account, devices.Registration{Device: device, Key: current.key}, current.ip, true)
		return err
	})
	s.replyDeviceRegistration(w, r, result, err)
}

func (s *Services) DeviceApprovals(ctx context.Context, accountID string) (wire.DeviceApprovalsResponse, error) {
	result := wire.DeviceApprovalsResponse{Approvals: []wire.DeviceApprovalSummary{}}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,p.device_json,p.created_at,p.expires_at
		FROM device_approvals p JOIN accounts a ON a.id=p.account_id AND a.auth_generation=p.auth_generation
		WHERE p.account_id=? AND p.status='pending' AND p.expires_at>? AND a.status='active'
		ORDER BY p.created_at,p.id`, accountID, s.ring.Clock.Now().Unix())
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var summary wire.DeviceApprovalSummary
		var deviceJSON string
		if err := rows.Scan(&summary.ID, &deviceJSON, &summary.CreatedAt, &summary.ExpiresAt); err != nil {
			return result, err
		}
		device, err := decodeIdentity([]byte(deviceJSON))
		if err != nil {
			return result, err
		}
		summary.Name, summary.Platform = device.Name, device.Platform
		result.Approvals = append(result.Approvals, summary)
	}
	return result, rows.Err()
}

func (s *Services) DecideDeviceApproval(ctx context.Context, tx *sql.Tx, actor auth.Actor, id string, approve bool) error {
	if !wire.ValidDeviceApprovalID(id) {
		return badRequest()
	}
	kind, actorID := "user", actor.AccountID
	if actor.DeviceUUID != "" {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		kind, actorID = "device", actor.DeviceUUID
	}
	status := "denied"
	if approve {
		status = "approved"
	}
	result, err := tx.ExecContext(ctx, `UPDATE device_approvals SET status=? WHERE id=? AND account_id=?
		AND status='pending' AND expires_at>? AND auth_generation=
		(SELECT auth_generation FROM accounts WHERE id=? AND status='active')`,
		status, id, actor.AccountID, s.ring.Clock.Now().Unix(), actor.AccountID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return auth.Reject(wire.CodeNotFound, "没有可处理的设备批准请求")
	}
	return s.Devices.Audit.Write(ctx, tx, audit.Entry{ActorKind: kind, ActorID: actorID,
		Action: "device.approval." + status, Target: id, IP: actor.IP})
}

func (s *Services) listDeviceApprovals(w http.ResponseWriter, r *http.Request) {
	if len(auth.RequestBody(r.Context())) != 0 {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(r.Context())
	result, err := s.DeviceApprovals(r.Context(), actor.AccountID)
	if r.URL.Query().Get(wire.LinuxDevicesQuery) != "1" {
		result.Approvals = slices.DeleteFunc(result.Approvals, func(approval wire.DeviceApprovalSummary) bool {
			return approval.Platform == wire.PlatformLinux
		})
	}
	s.reply(w, http.StatusOK, result, err)
}

func (s *Services) decideDeviceApproval(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Approve *bool `json:"approve"`
	}
	ctx := r.Context()
	if httpx.DecodeJSON(auth.RequestBody(ctx), &request) != nil || request.Approve == nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		return s.DecideDeviceApproval(ctx, tx, actor, r.PathValue("id"), *request.Approve)
	})
	s.reply(w, http.StatusOK, wire.OKResponse{OK: true}, err)
}
