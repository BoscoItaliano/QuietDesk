package organizations

import (
	"context"
	"database/sql"

	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type ManagementToken struct {
	ID        string `json:"id"`
	Scope     string `json:"scope"`
	Secret    string `json:"secret,omitempty"`
	ExpiresAt int64  `json:"expiresAt"`
}

const MaxManagementTokenHours = 24
const maxManagementTokens = 10

func (s *Service) ManagementTokens(ctx context.Context, actor auth.Actor, org string) ([]ManagementToken, error) {
	var tokens []ManagementToken
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,scope,expires_at FROM organization_management_tokens
			WHERE organization_id=? AND account_id=? AND revoked_at IS NULL AND expires_at>? ORDER BY expires_at,id`,
			org, actor.AccountID, s.Clock.Now().Unix())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var token ManagementToken
			if err := rows.Scan(&token.ID, &token.Scope, &token.ExpiresAt); err != nil {
				return err
			}
			tokens = append(tokens, token)
		}
		return rows.Err()
	})
	return tokens, err
}

func (s *Service) IssueManagementToken(ctx context.Context, actor auth.Actor, org, scope string, hours int) (ManagementToken, error) {
	var token ManagementToken
	if (scope != AuditRead && scope != AuditExport) || hours < 1 || hours > MaxManagementTokenHours {
		return token, invalid()
	}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM organization_management_tokens
			WHERE organization_id=? AND account_id=? AND revoked_at IS NULL AND expires_at>?`, org, actor.AccountID, now).Scan(&count); err != nil {
			return err
		}
		if count >= maxManagementTokens {
			return conflict("已达到有效管理令牌数量上限")
		}
		id, err := auth.NewUUID()
		if err != nil {
			return err
		}
		secret, err := auth.RandomToken()
		if err != nil {
			return err
		}
		digest, err := auth.TokenDigest(secret)
		if err != nil {
			return err
		}
		token = ManagementToken{ID: id, Scope: scope, Secret: secret, ExpiresAt: now + int64(hours)*3600}
		_, err = tx.ExecContext(ctx, `INSERT INTO organization_management_tokens(id,organization_id,account_id,token_hash,scope,expires_at)
			VALUES(?,?,?,?,?,?)`, id, org, actor.AccountID, digest, scope, token.ExpiresAt)
		if err != nil {
			return err
		}
		return s.managementTokenAudit(ctx, tx, actor, org, id, "issued")
	})
	return token, err
}

func (s *Service) RevokeManagementToken(ctx context.Context, actor auth.Actor, org, id string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, actor.AccountID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE organization_management_tokens SET revoked_at=?
			WHERE organization_id=? AND account_id=? AND id=? AND revoked_at IS NULL`, s.Clock.Now().Unix(), org, actor.AccountID, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		return s.managementTokenAudit(ctx, tx, actor, org, id, "revoked")
	})
}

func (s *Service) managementTokenAudit(ctx context.Context, tx *sql.Tx, actor auth.Actor, org, id, operation string) error {
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: actor.AccountID, AccountID: actor.AccountID,
		Action: "organization.management_token." + operation, Target: id, OrganizationID: org,
		OrganizationResource: id, CorrelationID: id, Outcome: "ok"})
}
