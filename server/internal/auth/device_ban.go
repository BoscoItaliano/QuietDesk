package auth

import (
	"context"
	"crypto/ed25519"

	"quietdesk/account/wire"
	"quietdesk/server/internal/store"
)

// CheckDeviceBan applies to signed bootstrap registration and final admission.
func CheckDeviceBan(ctx context.Context, db store.DBTX, uuid string, key ed25519.PublicKey) error {
	var banned bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_bans WHERE device_uuid=? OR sign_pub=?)`,
		uuid, []byte(key)).Scan(&banned)
	if err != nil {
		return err
	}
	if banned {
		return Reject(wire.CodeAccountDisabled, "账号已停用")
	}
	return nil
}
