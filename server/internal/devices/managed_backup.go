package devices

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

// BackupPolicy authorizes a local target for a particular tenant and machine.
// Until is the connection expiry. Retention limits access to newly created snapshots.
type BackupPolicy struct {
	Organization string `json:"organization"`
	Machine      string `json:"machine"`
	Target       string `json:"target"`
	Until        int64  `json:"until"`
	Retention    int64  `json:"retentionSeconds"`
}

func LoadBackupPolicies(path string) ([]BackupPolicy, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return nil, err
	}
	var policies []BackupPolicy
	if len(data) == 1<<20 || json.Unmarshal(data, &policies) != nil {
		return nil, errors.New("invalid managed backup configuration")
	}
	for _, p := range policies {
		if !wire.ValidUUID(p.Organization) || !wire.ValidDeviceUUID(p.Machine) || !wire.ValidUUID(p.Target) ||
			p.Until <= 0 || p.Retention <= 0 || p.Retention > 365*86400 {
			return nil, errors.New("invalid managed backup policy")
		}
	}
	return policies, nil
}

func (s *Service) ManagedBackup(ctx context.Context, id string, key ed25519.PublicKey, req wire.ManagedBackupRequest, policies []BackupPolicy) (wire.ManagedBackupGrant, error) {
	var grant wire.ManagedBackupGrant
	if req.Version <= 0 || !wire.ValidUUID(req.Target) || !wire.ValidUUID(req.Operation) || !wire.ValidUUID(req.Snapshot) ||
		(req.Action != "backup" && req.Action != "restore") ||
		(req.Stage != "start" && req.Stage != "publish" && req.Stage != "succeeded" && req.Stage != "failed") ||
		(req.Stage == "publish" && req.ExpiresAt <= 0) {
		return grant, badRegistration()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		m, err := activeMachine(ctx, tx, id, key, req.Version)
		if err != nil {
			return err
		}
		denied := auth.Reject(wire.CodeNotAllowed, "此受管设备未获准使用所选备份目标")
		if m.State != wire.MachineBound {
			return denied
		}
		var org string
		err = tx.QueryRowContext(ctx, `SELECT organization_id FROM organization_machines WHERE machine_id=? AND custodian_id=?`, id, m.account).Scan(&org)
		if errors.Is(err, sql.ErrNoRows) {
			return denied
		}
		if err != nil {
			return err
		}
		var policy BackupPolicy
		for _, p := range policies {
			if p.Organization == org && p.Machine == id && p.Target == req.Target {
				policy = p
				break
			}
		}
		if policy.Target == "" {
			return denied
		}
		now := s.Clock.Now().Unix()
		if policy.Until <= now || (req.Stage == "publish" && req.ExpiresAt <= now) {
			return auth.Reject(wire.CodeExpired, "备份目标授权或快照已过期")
		}
		grant = wire.ManagedBackupGrant{Organization: org, Now: now, ExpiresAt: now + policy.Retention}
		return s.Audit.Write(ctx, tx, audit.Entry{
			ActorKind: "machine", ActorID: id, AccountID: m.account, OrganizationID: org,
			Action: "organization.backup." + req.Action + "." + req.Stage, Target: req.Target,
			OrganizationResource: id, CorrelationID: req.Operation, Outcome: req.Stage,
			Detail: map[string]any{"snapshot": req.Snapshot, "provider": "local-posix-tar"},
		})
	})
	return grant, err
}
