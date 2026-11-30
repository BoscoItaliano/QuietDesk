package sessions

import (
	"context"
	"database/sql"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type Operator struct {
	AccountID string
	IP        string
}

type AdminEndResult struct {
	PolicyPending bool
}

func operatorRole(ctx context.Context, db store.DBTX, operator Operator) (string, error) {
	var role string
	err := db.QueryRowContext(ctx, `SELECT role FROM accounts WHERE id=? AND status='active'`, operator.AccountID).Scan(&role)
	if err == sql.ErrNoRows || err == nil && role != "admin" && role != "superadmin" {
		return "", notAllowed
	}
	return role, err
}

func (s *Service) EndByAdmin(ctx context.Context, operator Operator, id string) (AdminEndResult, error) {
	if !wire.ValidSessionID(id) {
		return AdminEndResult{}, badRequest
	}
	ctx = audit.WithOperator(ctx, operator.AccountID, operator.IP)
	var removed string
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		role, err := operatorRole(ctx, tx, operator)
		if err != nil {
			return err
		}
		x, err := readSession(ctx, tx, id)
		if err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		if !x.live(now) {
			return notFound
		}
		if role == "admin" {
			var privileged bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE id IN (?,?) AND role<>'user')`,
				x.viewer.AccountID, x.host.AccountID).Scan(&privileged); err != nil {
				return err
			}
			if privileged {
				return auth.Reject(wire.CodeNotAllowed, "没有权限结束管理员的会话")
			}
		}
		removed, err = s.finish(ctx, tx, x, auth.Actor{}, "admin", wire.SessionDenied, now)
		return err
	})
	if err != nil || removed == "" {
		return AdminEndResult{}, err
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	version, err := s.syncPolicy(cleanup, removed)
	if err == nil {
		err = s.Lines.WaitForPolicy(cleanup, removed, version)
	}
	s.failure("confirm administrator grant withdrawal", err)
	return AdminEndResult{PolicyPending: err != nil}, nil
}

func (s *Service) SuspensionUntil(ctx context.Context, account string) (int64, error) {
	var until int64
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE((SELECT until FROM session_blocks WHERE account_id=? AND until>?),0)`,
		account, s.Clock.Now().Unix()).Scan(&until)
	return until, err
}

func (s *Service) ClearSuspension(ctx context.Context, operator Operator, account string) error {
	ctx = audit.WithOperator(ctx, operator.AccountID, operator.IP)
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		role, err := operatorRole(ctx, tx, operator)
		if err != nil {
			return err
		}
		var targetRole string
		if err := tx.QueryRowContext(ctx, `SELECT role FROM accounts WHERE id=?`, account).Scan(&targetRole); err != nil {
			return err
		}
		if role == "admin" && targetRole != "user" {
			return notAllowed
		}
		var until int64
		if err := tx.QueryRowContext(ctx, `DELETE FROM session_blocks WHERE account_id=? AND until>? RETURNING until`,
			account, s.Clock.Now().Unix()).Scan(&until); err != nil {
			return err
		}
		return (audit.Log{Clock: s.Clock}).Write(ctx, tx, audit.Entry{Action: "session.viewer_unsuspended", Target: account,
			Detail: map[string]any{"previousUntil": until}})
	})
}
