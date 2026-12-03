package browserhost

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/store"
)

const hostLease = 15

var routeFormat = regexp.MustCompile(`^[A-Z2-7]{26}$`)

type Service struct {
	DB    *sql.DB
	Clock clock.Clock
}

type Target struct {
	Route, Name, Origin, Fingerprint string
	Issued                           bool
}

func gone() error    { return auth.Reject(wire.CodeExpired, "网页会话已结束或过期") }
func invalid() error { return auth.Reject(wire.CodeBadRequest, "网页信令格式无效") }
func replay() error  { return auth.Reject(wire.CodeReplay, "网页会话凭据已使用") }

func requireRow(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return gone()
	}
	return err
}

func validRegistration(r wire.BrowserHostRegistration, now int64) bool {
	fingerprint, hexErr := hex.DecodeString(r.Fingerprint)
	return len(r.Origin) <= 255 && strings.ToLower(r.Origin) == r.Origin && wire.ValidServerURL(r.Origin, true) &&
		hexErr == nil && len(fingerprint) == 32 && r.Expires > now && r.Expires <= now+310
}

func (s Service) Host(ctx context.Context, actor auth.Actor, req wire.BrowserHostRequest) (wire.BrowserHostReply, error) {
	var reply wire.BrowserHostReply
	now := s.Clock.Now().Unix()
	if !routeFormat.MatchString(req.Route) ||
		req.Open != nil && !validRegistration(*req.Open, now) ||
		req.Answer != nil && (len(req.Answer.Statement) == 0 || len(req.Answer.Statement) > wire.BrowserAnswerLimit || len(req.Answer.Signature) != 86) {
		return reply, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		switch {
		case req.Close:
			_, err := tx.ExecContext(ctx, `DELETE FROM browser_host_sessions WHERE route=? AND device_uuid=?`, req.Route, actor.DeviceUUID)
			return err
		case req.Open != nil:
			if _, err := tx.ExecContext(ctx, `DELETE FROM browser_host_sessions WHERE device_uuid=?`, actor.DeviceUUID); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO browser_host_sessions(route,device_uuid,origin,fingerprint,expires_at,host_seen_at)
				VALUES(?,?,?,?,?,?)`, req.Route, actor.DeviceUUID, req.Open.Origin, req.Open.Fingerprint, req.Open.Expires, now)
			return err
		}
		var offer []byte
		err := tx.QueryRowContext(ctx, `UPDATE browser_host_sessions SET host_seen_at=?
			WHERE route=? AND device_uuid=? AND expires_at>?1 AND host_seen_at>?
			AND (web_session IS NULL OR EXISTS (SELECT 1 FROM web_sessions WHERE id_hash=web_session AND expires_at>?1))
			RETURNING offer`, now, req.Route, actor.DeviceUUID, now-hostLease).Scan(&offer)
		if err != nil {
			return requireRow(err)
		}
		if req.Answer != nil {
			body, err := json.Marshal(req.Answer)
			if err != nil {
				return err
			}
			result, err := tx.ExecContext(ctx, `UPDATE browser_host_sessions SET answer=? WHERE route=?
				AND offer_claimed=1 AND answer IS NULL AND answer_claimed=0`, body, req.Route)
			if err != nil {
				return err
			}
			updated, err := result.RowsAffected()
			if err == nil && updated == 0 {
				return replay()
			}
			return err
		}
		if offer == nil {
			return nil
		}
		if err := json.Unmarshal(offer, &reply.Offer); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE browser_host_sessions SET offer=NULL,offer_claimed=1 WHERE route=?`, req.Route)
		return err
	})
	return reply, err
}

const fromActive = ` FROM browser_host_sessions b JOIN devices d ON d.uuid=b.device_uuid
	JOIN accounts a ON a.id=d.account_id WHERE b.expires_at>?1 AND b.host_seen_at>?
	AND (b.web_session IS NULL OR EXISTS (SELECT 1 FROM web_sessions WHERE id_hash=b.web_session AND expires_at>?1))
	AND d.status='active' AND a.status='active'`

func (s Service) Targets(ctx context.Context, account string) ([]Target, error) {
	now := s.Clock.Now().Unix()
	rows, err := s.DB.QueryContext(ctx, `SELECT b.route,d.name,b.origin,b.fingerprint,b.ticket_hash IS NOT NULL`+
		fromActive+` AND d.account_id=? ORDER BY d.name,b.route LIMIT 100`, now, now-hostLease, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []Target
	for rows.Next() {
		var target Target
		if err := rows.Scan(&target.Route, &target.Name, &target.Origin, &target.Fingerprint, &target.Issued); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

func (s Service) Grant(ctx context.Context, account string, session []byte, route, ip, operation string) (string, error) {
	if !routeFormat.MatchString(route) || (operation != "grant" && operation != "revoke") {
		return "", invalid()
	}
	now := s.Clock.Now().Unix()
	var token string
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var browserDevice string
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(b.browser_device,'')`+fromActive+
			` AND b.route=? AND d.account_id=? AND EXISTS (SELECT 1 FROM web_sessions WHERE id_hash=? AND account_id=? AND expires_at>?1)`,
			now, now-hostLease, route, account, session, account).Scan(&browserDevice)
		if err != nil {
			return requireRow(err)
		}
		action := "browser.device.revoke"
		if operation == "revoke" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM browser_host_sessions WHERE route=?`, route); err != nil {
				return err
			}
		} else {
			if browserDevice != "" {
				return replay()
			}
			token, err = auth.RandomToken()
			if err != nil {
				return err
			}
			hash, err := auth.TokenDigest(token)
			if err != nil {
				return err
			}
			browserDevice, err = auth.NewUUID()
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE browser_host_sessions SET web_session=?,browser_device=?,ticket_hash=? WHERE route=?`,
				session, browserDevice, hash, route); err != nil {
				return err
			}
			action = "browser.device.register"
		}
		return (audit.Log{Clock: s.Clock}).Write(ctx, tx, audit.Entry{
			ActorKind: "account", ActorID: account, AccountID: account, Action: action, Target: route, IP: ip,
			Detail: map[string]any{"browser_device": browserDevice},
		})
	})
	return token, err
}

type BrowserRequest struct {
	Route string             `json:"route"`
	Token string             `json:"token"`
	Offer *wire.BrowserOffer `json:"offer,omitempty"`
	Close bool               `json:"close,omitempty"`
}

func (s Service) Exchange(ctx context.Context, origin string, request BrowserRequest) (bool, json.RawMessage, error) {
	hash, err := auth.TokenDigest(request.Token)
	if err != nil || !routeFormat.MatchString(request.Route) ||
		request.Offer != nil && (len(request.Offer.SDP) == 0 || len(request.Offer.SDP) > wire.BrowserOfferLimit || len(request.Offer.MAC) != 43) {
		return false, nil, invalid()
	}
	now := s.Clock.Now().Unix()
	var allowed bool
	var answer json.RawMessage
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var offered, claimed bool
		var stored []byte
		err := tx.QueryRowContext(ctx, `SELECT b.offer IS NOT NULL OR b.offer_claimed,b.answer_claimed,b.answer`+fromActive+
			` AND b.route=? AND b.ticket_hash=? AND b.origin=?`, now, now-hostLease, request.Route, hash, origin).
			Scan(&offered, &claimed, &stored)
		if err != nil {
			return requireRow(err)
		}
		allowed = true
		switch {
		case request.Close:
			_, err = tx.ExecContext(ctx, `DELETE FROM browser_host_sessions WHERE route=?`, request.Route)
		case request.Offer != nil:
			if offered {
				return replay()
			}
			body, err := json.Marshal(request.Offer)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE browser_host_sessions SET offer=? WHERE route=?`, body, request.Route)
			return err
		case claimed:
			return replay()
		case stored != nil:
			answer = stored
			_, err = tx.ExecContext(ctx, `UPDATE browser_host_sessions SET answer=NULL,answer_claimed=1 WHERE route=?`, request.Route)
		}
		return err
	})
	return allowed, answer, err
}
