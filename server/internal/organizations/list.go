package organizations

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

const PageSize = 25

func (s *Service) List(ctx context.Context, actor auth.Actor, req wire.OrganizationListRequest) (wire.OrganizationPage, error) {
	page := wire.OrganizationPage{Entries: []wire.OrganizationListEntry{}}
	if req.After != "" && !wire.ValidUUID(req.After) {
		return page, invalid()
	}
	if (req.View == "organizations" && req.OrganizationID != "") ||
		(req.View != "organizations" && !wire.ValidUUID(req.OrganizationID)) {
		return page, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := active(ctx, tx, actor); err != nil {
			return err
		}
		if req.OrganizationID != "" {
			principal, err := Principal(ctx, tx, req.OrganizationID, actor.AccountID)
			if err != nil && req.View == "team-devices" {
				var failure auth.Failure
				if errors.As(err, &failure) {
					principal, err = delegatedPrincipal(ctx, tx, req.OrganizationID, actor.AccountID, s.Clock.Now().Unix())
				}
			}
			if err != nil {
				return err
			}
			if (req.View == "invites" || req.View == "deployment") && !principal.Role.Manages() {
				return denied()
			}
			page.Organization = &principal
		}
		delegated := page.Organization != nil && page.Organization.Role == wire.OrganizationTechnician
		rows, scan, err := listRows(ctx, tx, actor.AccountID, actor.DeviceUUID, req, s.Clock.Now().Unix(), delegated)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Entries) == PageSize {
				page.Next = page.Entries[PageSize-1].ID
				break
			}
			var entry wire.OrganizationListEntry
			if err := scan(rows, &entry); err != nil {
				return err
			}
			page.Entries = append(page.Entries, entry)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if req.View == "team-devices" {
			required, err := hostAccessRequired(ctx, tx, req.OrganizationID)
			if err != nil {
				return err
			}
			for i := range page.Entries {
				entry := &page.Entries[i]
				if entry.DesktopAccess == "self" {
					continue
				}
				if delegated {
					_, _, err := s.desktopAccess(ctx, tx, actor, req.OrganizationID, entry.ID)
					var failure auth.Failure
					if errors.As(err, &failure) {
						entry.DesktopAccess = "denied"
						continue
					}
					if err != nil {
						return err
					}
				} else if required {
					entry.DesktopAccess = "approval-required"
				} else if !page.Organization.Role.Manages() {
					entry.DesktopAccess = "denied"
				}
				if entry.DesktopAccess == "available" || entry.DesktopAccess == "view-only-capable" {
					policy, err := sessionPolicy(ctx, tx, Resource{OrganizationID: req.OrganizationID, MachineID: entry.ID, GroupID: entry.GroupID})
					if err != nil {
						return err
					}
					if !policy.SupportedBy(entry.DesktopAccess == "available", entry.DesktopAccess == "view-only-capable") {
						entry.DesktopAccess = "unsupported"
					} else if policy.DenyControl {
						entry.DesktopAccess = "view"
					} else {
						entry.DesktopAccess = "available"
					}
				}
			}
		}
		return nil
	})
	return page, err
}

type scanEntry func(*sql.Rows, *wire.OrganizationListEntry) error

func listRows(ctx context.Context, tx *sql.Tx, account, device string, req wire.OrganizationListRequest, now int64, delegated bool) (*sql.Rows, scanEntry, error) {
	scope := req.OrganizationID
	var query string
	var scan scanEntry
	var args []any
	switch req.View {
	case "organizations":
		query = `SELECT o.id,o.name,CASE WHEN o.owner_id=m.account_id THEN 'owner' ELSE m.role END
			FROM organization_members m JOIN organizations o ON o.id=m.organization_id
			WHERE m.account_id=? AND m.organization_id>?
			UNION ALL SELECT o.id,o.name,'technician' FROM organizations o WHERE o.id>?
			AND EXISTS(SELECT 1 FROM organization_delegations d WHERE d.organization_id=o.id
				AND d.account_id=? AND d.revoked_at IS NULL AND d.ends_at>?)
			AND NOT EXISTS(SELECT 1 FROM organization_members m WHERE m.organization_id=o.id AND m.account_id=?)
			ORDER BY 1`
		args = []any{account, req.After, req.After, account, now, account}
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error { return r.Scan(&e.ID, &e.Name, &e.Role) }
	case "members":
		query = `SELECT m.account_id,a.username,CASE WHEN o.owner_id=m.account_id THEN 'owner' ELSE m.role END,
			a.status='active' FROM organization_members m JOIN organizations o ON o.id=m.organization_id
			JOIN accounts a ON a.id=m.account_id
			WHERE m.organization_id=? AND m.account_id>? ORDER BY m.account_id`
		args = []any{scope, req.After}
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error {
			return r.Scan(&e.ID, &e.Name, &e.Role, &e.Active)
		}
	case "groups":
		query = `SELECT id,name FROM organization_groups WHERE organization_id=? AND id>? ORDER BY id`
		args = []any{scope, req.After}
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error { return r.Scan(&e.ID, &e.Name) }
	case "team-devices":
		query = `SELECT r.machine_id,d.name,r.custodian_id,COALESCE(r.group_id,''),
			COALESCE(g.name,''),COALESCE(NULLIF(a.display_name,''),a.username),
			CASE WHEN d.uuid=? THEN 'self'
			WHEN m.state='bound' AND d.status='active' AND a.status='active'
			AND EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?)
			THEN CASE
				WHEN EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?) THEN 'available'
				WHEN EXISTS(SELECT 1 FROM json_each(d.caps_json) WHERE value=?) THEN 'view-only-capable'
				ELSE 'unsupported' END
			ELSE 'unsupported' END
			FROM organization_machines r JOIN managed_machines m ON m.id=r.machine_id
			JOIN devices d ON d.uuid=m.device_uuid JOIN accounts a ON a.id=r.custodian_id
			LEFT JOIN organization_groups g ON g.organization_id=r.organization_id AND g.id=r.group_id
			WHERE r.organization_id=? AND r.machine_id>?`
		args = []any{device, wire.OrganizationHostCapability, wire.OrganizationPolicyCapability, wire.OrganizationViewOnlyCapability, scope, req.After}
		if delegated {
			query += ` AND EXISTS(SELECT 1 FROM organization_delegations d WHERE d.organization_id=r.organization_id
				AND d.group_id=r.group_id AND d.account_id=? AND d.revoked_at IS NULL AND d.ends_at>?)`
			args = append(args, account, now)
		}
		query += " ORDER BY r.machine_id"
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error {
			if err := r.Scan(&e.ID, &e.Name, &e.Custodian, &e.GroupID, &e.GroupName, &e.OwnerName, &e.DesktopAccess); err != nil {
				return err
			}
			if delegated {
				e.Custodian, e.OwnerName = "", ""
			}
			return nil
		}
	case "machines":
		query = `SELECT r.machine_id,d.name,r.custodian_id,COALESCE(g.id,''),COALESCE(g.name,''),a.status='active'
			FROM organization_machines r JOIN managed_machines m ON m.id=r.machine_id
			JOIN devices d ON d.uuid=m.device_uuid JOIN accounts a ON a.id=r.custodian_id
			LEFT JOIN organization_groups g ON g.organization_id=r.organization_id AND g.id=r.group_id
			WHERE r.organization_id=? AND r.machine_id>? ORDER BY r.machine_id`
		args = []any{scope, req.After}
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error {
			return r.Scan(&e.ID, &e.Name, &e.Custodian, &e.GroupID, &e.GroupName, &e.Active)
		}
	case "personal-machines":
		query = `SELECT m.id,d.name FROM managed_machines m JOIN devices d ON d.uuid=m.device_uuid
			WHERE m.account_id=? AND m.state='bound' AND d.status='active' AND m.id>?
			AND NOT EXISTS(SELECT 1 FROM organization_machines r WHERE r.machine_id=m.id) ORDER BY m.id`
		args = []any{account, req.After}
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error { return r.Scan(&e.ID, &e.Name) }
	case "deployment":
		query = `SELECT i.id,i.expires_at,CASE WHEN i.revoked_at IS NOT NULL THEN 'revoked'
			WHEN i.expires_at<=? THEN 'expired' WHEN i.remaining=0 THEN 'used' ELSE 'open' END,
			i.remaining,g.name,a.username
			FROM organization_deployment_invites i JOIN organization_groups g ON g.organization_id=i.organization_id AND g.id=i.group_id
			JOIN accounts a ON a.id=i.custodian_id
			WHERE i.organization_id=? AND i.id>? ORDER BY i.id`
		args = []any{now, scope, req.After}
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error {
			return r.Scan(&e.ID, &e.ExpiresAt, &e.Status, &e.Remaining, &e.GroupName, &e.Name)
		}
	case "invites":
		query = `SELECT id,expires_at,CASE WHEN consumed_at IS NOT NULL THEN 'used'
			WHEN revoked_at IS NOT NULL THEN 'revoked' WHEN expires_at<=? THEN 'expired' ELSE 'open' END
			FROM organization_invites WHERE organization_id=? AND id>? ORDER BY id`
		args = []any{now, scope, req.After}
		scan = func(r *sql.Rows, e *wire.OrganizationListEntry) error { return r.Scan(&e.ID, &e.ExpiresAt, &e.Status) }
	default:
		return nil, nil, invalid()
	}
	rows, err := tx.QueryContext(ctx, query+" LIMIT ?", append(args, PageSize+1)...)
	return rows, scan, err
}
