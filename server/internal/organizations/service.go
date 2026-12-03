package organizations

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

type Service struct {
	DB       *sql.DB
	Clock    clock.Clock
	Audit    audit.Log
	Presence *presence.Service
	Cipher   *secret.Cipher
}

// Principal resolves active membership and the current authorization revision in the caller's snapshot.
func Principal(ctx context.Context, db store.DBTX, organization, account string) (wire.Organization, error) {
	var p wire.Organization
	err := db.QueryRowContext(ctx, `SELECT o.id,o.name,o.owner_id,o.revision,
		CASE WHEN m.account_id=o.owner_id THEN 'owner' ELSE m.role END
		FROM organization_members m JOIN organizations o ON o.id=m.organization_id
		JOIN accounts a ON a.id=m.account_id AND a.status='active'
		WHERE o.id=? AND m.account_id=?`, organization, account).
		Scan(&p.ID, &p.Name, &p.OwnerID, &p.Revision, &p.Role)
	return p, found(err)
}

type Resource struct {
	MachineID      string
	DeviceUUID     string
	OrganizationID string
	GroupID        string
	CustodianID    string
	MachineVersion int64
	Revision       int64
}

// Machine resolves an active, bound organization resource in the caller's snapshot.
func Machine(ctx context.Context, db store.DBTX, organization, machine string) (Resource, error) {
	var result Resource
	err := db.QueryRowContext(ctx, `SELECT m.id,m.device_uuid,r.organization_id,COALESCE(r.group_id,''),
		r.custodian_id,m.version,o.revision FROM organization_machines r
		JOIN organizations o ON o.id=r.organization_id
		JOIN managed_machines m ON m.id=r.machine_id AND m.state='bound'
		JOIN devices d ON d.uuid=m.device_uuid AND d.status='active'
		JOIN accounts a ON a.id=r.custodian_id AND a.status='active'
		WHERE r.organization_id=? AND r.machine_id=?`, organization, machine).
		Scan(&result.MachineID, &result.DeviceUUID, &result.OrganizationID, &result.GroupID,
			&result.CustodianID, &result.MachineVersion, &result.Revision)
	return result, found(err)
}

func active(ctx context.Context, tx *sql.Tx, actor auth.Actor) error {
	if actor.DeviceUUID != "" {
		return auth.RequireActive(ctx, tx, actor)
	}
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM accounts WHERE id=?`, actor.AccountID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status != "active") {
		return auth.Reject(wire.CodeAccountDisabled, "账号已停用")
	}
	return err
}

func found(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Reject(wire.CodeNotFound, "没有找到组织或对应记录")
	}
	return err
}

func denied() error                 { return auth.Reject(wire.CodeDenied, "当前组织角色无权执行此操作") }
func invalid() error                { return auth.Reject(wire.CodeBadRequest, "组织请求格式无效") }
func conflict(message string) error { return auth.Reject(wire.CodeOrganizationConflict, message) }
