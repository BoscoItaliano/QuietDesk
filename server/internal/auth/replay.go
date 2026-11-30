package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/store"
)

type nonceKey [sha256.Size]byte

type nonceSlot struct {
	expires time.Time
	id      uint64
}

type nonceWindow struct {
	nonces   map[nonceKey]nonceSlot
	trimAt   time.Time
	capacity int
}

func (g *Guard) admitNonce(ctx context.Context, headers wire.RequestHeaders, now time.Time, window *nonceWindow, checkRate func() error) error {
	digest := nonceKey(sha256.Sum256([]byte("QuietDesk request nonce v1\x00" + headers.Device + "\x00" + headers.Nonce)))
	slot, err := g.reserveNonce(digest, now, window)
	if err != nil {
		return err
	}
	record := func(db store.DBTX) error {
		result, err := db.ExecContext(ctx, `INSERT INTO request_nonces(digest,expires_ns) VALUES(?,?)
			ON CONFLICT(digest) DO UPDATE SET expires_ns=excluded.expires_ns WHERE request_nonces.expires_ns<=?`,
			digest[:], slot.expires.UnixNano(), now.UnixNano())
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err == nil && count == 0 {
			return badSignature()
		}
		return err
	}
	if checkRate == nil {
		err = record(g.DB)
	} else {
		// Check durable duplicates before charging the device. Rejected requests leave the ledger untouched.
		err = store.Transaction(ctx, g.DB, func(tx *sql.Tx) error {
			if err := record(tx); err != nil {
				return err
			}
			return checkRate()
		})
	}
	if err != nil {
		g.mu.Lock()
		if window.nonces[digest].id == slot.id {
			delete(window.nonces, digest)
		}
		g.mu.Unlock()
	}
	return err
}

func (g *Guard) reserveNonce(key nonceKey, now time.Time, window *nonceWindow) (nonceSlot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Before(g.registered.nonces[key].expires) || now.Before(g.bootstrap.nonces[key].expires) {
		return nonceSlot{}, badSignature()
	}
	if !now.Before(window.trimAt) {
		for nonce, slot := range window.nonces {
			if !now.Before(slot.expires) {
				delete(window.nonces, nonce)
			}
		}
		window.trimAt = now.Add(30 * time.Second)
	}
	if len(window.nonces) >= window.capacity {
		return nonceSlot{}, Reject(wire.CodeUnavailable, "服务暂不可用")
	}
	g.nextNonceSlot++
	slot := nonceSlot{expires: now.Add(wire.RequestNonceLifetime), id: g.nextNonceSlot}
	window.nonces[key] = slot
	return slot, nil
}
