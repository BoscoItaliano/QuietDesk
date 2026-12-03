package organizations

import (
	"context"
	"database/sql"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/outbound"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

const (
	maxWebhooks     = 10
	webhookPageSize = 50
)

type Webhook struct {
	ID, Scope, Endpoint, KeyID string
	Revoked                    bool
}

type WebhookDelivery struct {
	AuditID              int64
	Action, State        string
	Attempts, HTTPStatus int
	Replays              int
}

type WebhookPage struct {
	Destinations []Webhook
	Selected     Webhook
	Deliveries   []WebhookDelivery
	Next         int64
}

func (s *Service) Webhooks(ctx context.Context, account, org, selected string, after int64, deadOnly bool) (WebhookPage, error) {
	var page WebhookPage
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, account); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,scope,endpoint,key_id FROM organization_webhooks
			WHERE organization_id=? AND revoked_at IS NULL ORDER BY id`, org)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item Webhook
			if err := rows.Scan(&item.ID, &item.Scope, &item.Endpoint, &item.KeyID); err != nil {
				return err
			}
			page.Destinations = append(page.Destinations, item)
		}
		if err := rows.Err(); err != nil || selected == "" {
			return err
		}
		d := &page.Selected
		d.ID = selected
		if err := tx.QueryRowContext(ctx, `SELECT scope,endpoint,key_id,revoked_at IS NOT NULL
			FROM organization_webhooks WHERE organization_id=? AND id=?`, org, selected).
			Scan(&d.Scope, &d.Endpoint, &d.KeyID, &d.Revoked); err != nil {
			return found(err)
		}
		deliveries, err := tx.QueryContext(ctx, `SELECT j.audit_id,a.action,j.state,j.attempts,j.http_status,j.replays
			FROM organization_webhook_deliveries j JOIN audit a ON a.id=j.audit_id AND a.organization_id=?
			WHERE j.destination=? AND j.audit_id>? AND (NOT ? OR j.state='dead')
			ORDER BY j.audit_id LIMIT ?`, org, selected, after, deadOnly, webhookPageSize+1)
		if err != nil {
			return err
		}
		defer deliveries.Close()
		for deliveries.Next() {
			if len(page.Deliveries) == webhookPageSize {
				page.Next = page.Deliveries[webhookPageSize-1].AuditID
				break
			}
			var item WebhookDelivery
			if err := deliveries.Scan(&item.AuditID, &item.Action, &item.State, &item.Attempts, &item.HTTPStatus, &item.Replays); err != nil {
				return err
			}
			page.Deliveries = append(page.Deliveries, item)
		}
		return deliveries.Err()
	})
	return page, err
}

type WebhookChange struct {
	Action, ID, Scope, Endpoint, KeyID string
	AuditID                            int64
	Replays                            int
}

func (s *Service) ChangeWebhook(ctx context.Context, actor auth.Actor, org string, req WebhookChange) (string, error) {
	if !wire.ValidDeviceUUID(req.ID) {
		return "", invalid()
	}
	if req.Action == "create" {
		if req.Scope != AuditExport && req.Scope != events.WebhookHelpdeskScope {
			return "", invalid()
		}
		endpoint, err := outbound.NormalizeHTTPS(req.Endpoint)
		if err != nil {
			return "", auth.Reject(wire.CodeBadRequest, err.Error())
		}
		req.Endpoint = endpoint
	}
	var revealed string
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		var result sql.Result
		var err error
		switch req.Action {
		case "create", "rotate":
			kid, key, sealed, err := s.webhookKey(req.ID, org)
			if err != nil {
				return err
			}
			if req.Action == "create" {
				var count int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM organization_webhooks
					WHERE organization_id=? AND revoked_at IS NULL`, org).Scan(&count); err != nil {
					return err
				}
				if count >= maxWebhooks {
					return conflict("已达到有效出站订阅数量上限")
				}
				result, err = tx.ExecContext(ctx, `INSERT INTO organization_webhooks(id,organization_id,account_id,scope,endpoint,key_id,signing_key)
					VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, req.ID, org, actor.AccountID, req.Scope, req.Endpoint, kid, sealed)
			} else {
				result, err = tx.ExecContext(ctx, `UPDATE organization_webhooks SET key_id=?,signing_key=?
					WHERE organization_id=? AND id=? AND revoked_at IS NULL AND key_id=?`, kid, sealed, org, req.ID, req.KeyID)
			}
			if err != nil {
				return err
			}
			revealed = key
		case "revoke":
			result, err = tx.ExecContext(ctx, `UPDATE organization_webhooks SET revoked_at=?,signing_key=NULL
				WHERE organization_id=? AND id=? AND revoked_at IS NULL`, s.Clock.Now().Unix(), org, req.ID)
		case "replay":
			result, err = tx.ExecContext(ctx, `UPDATE organization_webhook_deliveries
				SET state='pending',attempts=0,replays=replays+1,due_at=?,http_status=0
				WHERE audit_id=? AND state IN ('dead','delivered') AND replays=? AND destination=(
					SELECT id FROM organization_webhooks WHERE id=? AND organization_id=? AND revoked_at IS NULL)
				AND NOT EXISTS(SELECT 1 FROM audit a WHERE a.id=audit_id AND a.action IN (
					'organization.health.disk-pressure','organization.health.disk-recovered',
					'organization.health.agent-online','organization.health.agent-offline')
					AND NOT EXISTS(SELECT 1 FROM organization_machine_health h
						WHERE h.machine_id=a.organization_resource AND h.organization_id=a.organization_id
						AND a.id>h.enabled_after_audit_id))`,
				s.Clock.Now().Unix(), req.AuditID, req.Replays, req.ID, org)
		default:
			return invalid()
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return conflict("订阅或投递状态已变化，请刷新页面")
		}
		return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID,
			AccountID: actor.AccountID, IP: actor.IP, Action: "organization.webhook." + req.Action,
			Target: req.ID, OrganizationID: org, OrganizationResource: req.ID, Outcome: "ok",
			Detail: map[string]any{"auditId": req.AuditID}})
	})
	if err != nil {
		return "", err
	}
	return revealed, nil
}

func (s *Service) webhookKey(id, org string) (kid, key string, sealed []byte, err error) {
	kid, err = auth.NewUUID()
	if err != nil {
		return
	}
	key, err = auth.RandomToken()
	if err != nil {
		return
	}
	return kid, key, s.Cipher.Seal([]byte(key), secret.OrganizationWebhookAAD(id, org)), nil
}

func RewrapWebhooks(ctx context.Context, tx *sql.Tx, current, next *secret.Cipher) error {
	return secret.RewrapColumn(ctx, tx, current, next, "organization_webhooks", "signing_key", "id", "organization_id",
		secret.OrganizationWebhookAAD)
}
