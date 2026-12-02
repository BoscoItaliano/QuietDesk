package devices

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"unicode"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/store"
)

type Service struct {
	DB       *sql.DB
	Clock    clock.Clock
	Ring     keys.Ring
	ServerID string
	Events   events.Publisher
	Audit    audit.Log
}

type Registration struct {
	Device wire.DeviceRegistration
	Key    ed25519.PublicKey
}

var capPattern = regexp.MustCompile(`^[a-z0-9_.-]{1,64}$`)

func Validate(device wire.DeviceRegistration) (Registration, error) {
	if !wire.ValidDeviceUUID(device.UUID) || !wire.ValidDeviceName(device.Name) || !wire.ValidPlatform(device.Platform) ||
		!validDescription(device.Model) || !validDescription(device.OSVersion) || !ValidUpdateMetadata(device.AppVersion, device.Caps) {
		return Registration{}, badRegistration()
	}
	key, err := device.PublicKey()
	if err != nil {
		return Registration{}, badRegistration()
	}
	return Registration{device, key}, nil
}

func ValidUpdateMetadata(version string, caps []string) bool {
	if !validDescription(version) || len(caps) > 64 {
		return false
	}
	for _, cap := range caps {
		if !capPattern.MatchString(cap) {
			return false
		}
	}
	return true
}

func validDescription(value string) bool {
	return len(value) <= 128 && !strings.ContainsFunc(value, unicode.IsControl)
}

func badRegistration() error { return auth.Reject(wire.CodeBadRequest, "设备信息无效") }
func notFound() error        { return auth.Reject(wire.CodeNotFound, "设备不存在") }

func (s *Service) CheckClient(ctx context.Context, db store.DBTX, device wire.DeviceRegistration) error {
	key, err := device.PublicKey()
	if err != nil {
		return badRegistration()
	}
	if err := auth.CheckDeviceBan(ctx, db, device.UUID, key); err != nil {
		return err
	}
	settings, err := config.Read(ctx, db)
	if err != nil {
		return err
	}
	return checkClient(settings, device)
}

func checkClient(settings config.Settings, device wire.DeviceRegistration) error {
	minimum := settings.Policy.MinClient[device.Platform]
	if minimum != "" && !supportedVersion(device.AppVersion, minimum) {
		return auth.Reject(wire.CodeClientTooOld, "客户端版本过低，请升级后重试")
	}
	return nil
}

func (s *Service) Register(ctx context.Context, tx *sql.Tx, account wire.AccountSummary, input Registration, ip string) (wire.LoginResponse, error) {
	device := input.Device
	if err := auth.CheckDeviceBan(ctx, tx, device.UUID, input.Key); err != nil {
		return wire.LoginResponse{}, err
	}
	var machineIdentity bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM managed_machines WHERE id=? OR sign_pub=?)`,
		device.UUID, []byte(input.Key)).Scan(&machineIdentity); err != nil {
		return wire.LoginResponse{}, err
	}
	if machineIdentity {
		return wire.LoginResponse{}, auth.Reject(wire.CodeDeviceConflict, "设备标识或密钥已用于机器身份")
	}
	settings, err := config.Read(ctx, tx)
	if err != nil {
		return wire.LoginResponse{}, err
	}
	if err := checkClient(settings, device); err != nil {
		return wire.LoginResponse{}, err
	}
	var existing struct {
		nid                   int
		account, name, status string
		key                   []byte
	}
	err = tx.QueryRowContext(ctx, `SELECT nid,account_id,name,status,sign_pub FROM devices WHERE uuid=?`, device.UUID).
		Scan(&existing.nid, &existing.account, &existing.name, &existing.status, &existing.key)
	alreadyRegistered := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return wire.LoginResponse{}, err
	}
	if alreadyRegistered && subtle.ConstantTimeCompare(existing.key, input.Key) != 1 {
		return wire.LoginResponse{}, auth.Reject(wire.CodeDeviceConflict, "设备标识已被其他密钥使用")
	}
	if !alreadyRegistered || existing.account != account.ID || existing.status != "active" {
		var active, limit int
		err = tx.QueryRowContext(ctx, `SELECT COUNT(d.uuid),COALESCE(a.max_devices,?)
			FROM accounts a LEFT JOIN devices d ON d.account_id=a.id AND d.status='active'
			WHERE a.id=? GROUP BY a.id`, config.DefaultMaxDevices, account.ID).Scan(&active, &limit)
		if err != nil {
			return wire.LoginResponse{}, err
		}
		if active >= limit {
			return wire.LoginResponse{}, auth.Reject(wire.CodeDeviceLimit, "设备数量已达上限，请先移除旧设备")
		}
	}
	caps := device.Caps
	if caps == nil {
		caps = []string{}
	}
	encodedCaps, err := json.Marshal(caps)
	if err != nil {
		return wire.LoginResponse{}, err
	}
	now := s.Clock.Now().Unix()
	nid := existing.nid
	if alreadyRegistered {
		if existing.account == account.ID {
			device.Name = existing.name
		} else {
			if err := revokeEnrollmentLinks(ctx, tx, existing.account, device.UUID); err != nil {
				return wire.LoginResponse{}, err
			}
			if existing.status == "active" {
				if err := s.revocationEvent(ctx, tx, existing.account, device.UUID, now); err != nil {
					return wire.LoginResponse{}, err
				}
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE devices SET account_id=?,name=?,platform=?,model=?,
			app_version=?,os_version=?,caps_json=?,status='active',revoked_at=NULL,last_ip=?,
			last_seen_at=CASE WHEN account_id<>? THEN NULL ELSE last_seen_at END
			WHERE uuid=?`, account.ID, device.Name, device.Platform, device.Model, device.AppVersion,
			device.OSVersion, string(encodedCaps), ip, account.ID, device.UUID)
	} else {
		nid, err = insertDevice(ctx, tx, account.ID, device, input.Key, encodedCaps, now, ip)
	}
	if err != nil {
		return wire.LoginResponse{}, err
	}
	certificate, err := s.issue(ctx, tx, account.ID, device.UUID, nid, device.Name, device.Platform, input.Key, settings.Policy.CertTTL)
	if err != nil {
		return wire.LoginResponse{}, err
	}
	if err := s.Events.Publish(ctx, tx, events.Notification{AccountID: account.ID, ExcludeDevice: device.UUID,
		Type: wire.EventNewDevice, Data: wire.NewDeviceEvent{UUID: device.UUID, Name: device.Name, Platform: device.Platform, At: now}}); err != nil {
		return wire.LoginResponse{}, err
	}
	if err := s.changed(ctx, tx, account.ID); err != nil {
		return wire.LoginResponse{}, err
	}
	if err := s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: device.UUID, Action: "device.register",
		Target: account.ID, IP: ip}); err != nil {
		return wire.LoginResponse{}, err
	}
	return wire.LoginResponse{Account: account, Device: wire.DeviceSummary{UUID: device.UUID, NID: nid, Name: device.Name},
		Cert: certificate.Cert, CertExp: certificate.CertExp, ServerTime: now}, nil
}

func insertDevice(ctx context.Context, tx *sql.Tx, account string, device wire.DeviceRegistration, key []byte,
	caps []byte, now int64, ip string) (int, error) {
	for range 20 {
		number, err := rand.Int(rand.Reader, big.NewInt(900000000))
		if err != nil {
			return 0, err
		}
		nid := int(number.Int64()) + 100000000
		result, err := tx.ExecContext(ctx, `INSERT INTO devices(
			uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at,last_ip)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(nid) DO NOTHING`,
			device.UUID, account, nid, device.Name, device.Platform, device.Model, device.AppVersion,
			device.OSVersion, key, string(caps), now, ip)
		if err != nil {
			return 0, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if count == 1 {
			return nid, nil
		}
	}
	return 0, errors.New("cannot allocate a unique device ID")
}

func (s *Service) issue(ctx context.Context, tx *sql.Tx, account, uuid string, nid int, name, platform string,
	key []byte, ttl int64) (wire.CertificateResponse, error) {
	now := s.Clock.Now().Unix()
	expires := now + ttl
	token, err := s.Ring.SignCertificate(ctx, tx, wire.Certificate{
		Version: 1, Issuer: s.ServerID, AccountID: account, DeviceUUID: uuid, NID: nid, Name: name, Platform: platform,
		SignPub: wire.EncodeB64U(key), IssuedAt: now, ExpiresAt: expires,
	})
	return wire.CertificateResponse{Cert: token, CertExp: expires}, err
}

func (s *Service) Renew(ctx context.Context, actor auth.Actor) (wire.CertificateResponse, error) {
	var response wire.CertificateResponse
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		var nid int
		var name, platform string
		var pub []byte
		err = tx.QueryRowContext(ctx, `SELECT nid,name,platform,sign_pub FROM devices WHERE uuid=?`, actor.DeviceUUID).
			Scan(&nid, &name, &platform, &pub)
		if err != nil {
			return err
		}
		response, err = s.issue(ctx, tx, actor.AccountID, actor.DeviceUUID, nid, name, platform, pub, settings.Policy.CertTTL)
		return err
	})
	return response, err
}

func (s *Service) Rename(ctx context.Context, actor auth.Actor, uuid, name string) error {
	return s.rename(ctx, actor, uuid, name)
}

func (s *Service) RenameForAccount(ctx context.Context, account, uuid, name, ip string) error {
	return s.rename(ctx, auth.Actor{AccountID: account, IP: ip}, uuid, name)
}

func (s *Service) rename(ctx context.Context, actor auth.Actor, uuid, name string) error {
	if !wire.ValidDeviceUUID(uuid) || !wire.ValidDeviceName(name) {
		return badRegistration()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if actor.DeviceUUID != "" {
			if err := auth.RequireActive(ctx, tx, actor); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, `UPDATE devices SET name=?
			WHERE uuid=? AND account_id=? AND status='active'`, name, uuid, actor.AccountID)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil {
			return err
		} else if count == 0 {
			return notFound()
		}
		return s.changed(ctx, tx, actor.AccountID)
	})
}

func (s *Service) Revoke(ctx context.Context, actor auth.Actor, uuid string) (int64, error) {
	return s.revoke(ctx, actor.AccountID, actor.DeviceUUID, uuid, actor.IP)
}

func (s *Service) RevokeForAccount(ctx context.Context, account, uuid, ip string) error {
	_, err := s.revoke(ctx, account, "", uuid, ip)
	return err
}

func (s *Service) revoke(ctx context.Context, account, authenticatedDevice, uuid, ip string) (int64, error) {
	if !wire.ValidDeviceUUID(uuid) {
		return 0, notFound()
	}
	var revokedAt int64
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if authenticatedDevice != "" {
			if err := auth.RequireActive(ctx, tx, auth.Actor{AccountID: account, DeviceUUID: authenticatedDevice}); err != nil {
				return err
			}
		}
		revokedAt = s.Clock.Now().Unix()
		if err := s.RevokeInTransaction(ctx, tx, account, uuid, revokedAt); err != nil {
			return err
		}
		kind, actor := "device", authenticatedDevice
		if actor == "" {
			kind, actor = "account", account
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: kind, ActorID: actor, Action: "device.revoke", Target: uuid, IP: ip})
	})
	return revokedAt, err
}

func (s *Service) RevokeInTransaction(ctx context.Context, tx *sql.Tx, account, uuid string, revokedAt int64) error {
	result, err := tx.ExecContext(ctx, `UPDATE devices SET status='revoked',revoked_at=?
		WHERE uuid=? AND account_id=? AND status='active'`, revokedAt, uuid, account)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return notFound()
	}
	if err := revokeEnrollmentLinks(ctx, tx, account, uuid); err != nil {
		return err
	}
	if err := s.revocationEvent(ctx, tx, account, uuid, revokedAt); err != nil {
		return err
	}
	return nil
}

func revokeEnrollmentLinks(ctx context.Context, db store.DBTX, account, uuid string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM enroll_tokens WHERE account_id=? AND created_by=?`, account, uuid)
	return err
}

func (s *Service) revocationEvent(ctx context.Context, tx *sql.Tx, account, uuid string, at int64) error {
	if err := s.Events.Publish(ctx, tx, events.Notification{AccountID: account,
		Type: wire.EventDeviceRevoked, Data: wire.DeviceRevokedEvent{UUID: uuid, At: at}}); err != nil {
		return err
	}
	return s.changed(ctx, tx, account)
}

func (s *Service) changed(ctx context.Context, tx *sql.Tx, account string) error {
	return s.Events.Publish(ctx, tx, events.Notification{AccountID: account, Type: wire.EventDirectoryChanged})
}
