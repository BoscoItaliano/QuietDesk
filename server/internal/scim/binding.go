package scim

import (
	"context"
	"database/sql"
	"errors"

	"quietdesk/server/internal/store"
)

var ErrBinding = errors.New("enterprise identity is unavailable for this account")

// BindOIDC runs in the local account's confirmed OIDC link transaction.
func BindOIDC(ctx context.Context, tx *sql.Tx, org, account, issuer, client, subject string) error {
	var id string
	var current sql.NullString
	var eligible bool
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.account_id,
		r.active AND m.role='member' AND o.owner_id<>m.account_id
		FROM scim_resources r JOIN organizations o ON o.id=r.organization_id
		JOIN organization_members m ON m.organization_id=o.id AND m.account_id=?
		WHERE r.organization_id=? AND r.kind='Users' AND r.external_id=? AND r.issuer=? AND r.client_id=?`,
		account, org, subject, issuer, client).Scan(&id, &current, &eligible)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var boundElsewhere bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM scim_resources WHERE organization_id=?
		AND kind='Users' AND account_id=? AND id<>?)`, org, account, id).Scan(&boundElsewhere)
	if err != nil {
		return err
	}
	if !eligible || boundElsewhere || (current.Valid && current.String != account) {
		return ErrBinding
	}
	_, err = tx.ExecContext(ctx, `UPDATE scim_resources SET account_id=? WHERE organization_id=? AND kind='Users' AND id=?`, account, org, id)
	return err
}

func ManagedMembership(ctx context.Context, db store.DBTX, org, account string, disabledOnly bool) (bool, error) {
	var managed bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM scim_resources
		WHERE organization_id=? AND account_id=? AND (NOT ? OR active=0))`, org, account, disabledOnly).Scan(&managed)
	return managed, err
}
