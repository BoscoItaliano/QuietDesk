package organizations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/store"
)

func (s *Service) NoticeSubscription(ctx context.Context, org, account string, enabled *bool) (bool, error) {
	var subscribed bool
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, account); err != nil {
			return err
		}
		if enabled != nil {
			if *enabled {
				_, err := tx.ExecContext(ctx, `INSERT INTO organization_notice_subscriptions(organization_id,account_id)
					VALUES(?,?) ON CONFLICT DO NOTHING`, org, account)
				if err != nil {
					return err
				}
			} else {
				_, err := tx.ExecContext(ctx, `DELETE FROM organization_notice_subscriptions WHERE organization_id=? AND account_id=?`, org, account)
				if err != nil {
					return err
				}
			}
		}
		return tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization_notice_subscriptions
			WHERE organization_id=? AND account_id=?)`, org, account).Scan(&subscribed)
	})
	return subscribed, err
}

// DeliverNotice claims one job before sending. A failed or ambiguous send is
// consumed to avoid duplicate messages on SMTP acknowledgement failures.
func (s *Service) DeliverNotice(ctx context.Context, sender mail.Sender) error {
	if !sender.Available() {
		return nil
	}
	var email, action, org, machine, correlation string
	var at int64
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var id int64
		var account string
		err := tx.QueryRowContext(ctx, `SELECT audit_id,account_id FROM organization_notice_delivery
			ORDER BY audit_id,account_id LIMIT 1`).Scan(&id, &account)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM organization_notice_delivery WHERE audit_id=? AND account_id=?`, id, account); err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT a.email,e.action,e.organization_id,e.organization_resource,e.correlation_id,e.at
			FROM audit e JOIN organizations o ON o.id=e.organization_id
			JOIN organization_notice_subscriptions s ON s.organization_id=o.id AND s.account_id=?
			JOIN organization_members m ON m.organization_id=o.id AND m.account_id=s.account_id
			JOIN accounts a ON a.id=m.account_id AND a.status='active' AND a.email_verified=1 AND a.email<>''
			WHERE e.id=? AND (o.owner_id=a.id OR m.role='admin')`, account, id).
			Scan(&email, &action, &org, &machine, &correlation, &at)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if errors.Is(err, sql.ErrNoRows) || err == nil && email == "" {
		return nil
	}
	if err != nil {
		return err
	}
	purpose := mail.OrganizationVisit
	switch action {
	case "organization.device.offline":
		purpose = mail.OrganizationOffline
	case "organization.health.agent-online":
		purpose = mail.OrganizationAgentOnline
	case "organization.health.agent-offline":
		purpose = mail.OrganizationAgentOffline
	case "organization.health.disk-pressure":
		purpose = mail.OrganizationDiskPressure
	case "organization.health.disk-recovered":
		purpose = mail.OrganizationDiskRecovered
	}
	payload := fmt.Sprintf("组织 ID：%s\r\n设备 ID：%s\r\n关联 ID：%s\r\n时间：%s",
		org, machine, correlation, time.Unix(at, 0).UTC().Format(time.RFC3339))
	return sender.Send(ctx, email, purpose, payload)
}
