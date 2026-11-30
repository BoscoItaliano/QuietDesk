package lines

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type RelayConfigMetadata struct {
	ID, Name, Address, CertSHA256 string
}

type RelayConfigInput struct {
	RelayConfigMetadata
	AccessKey string
}

type RelayConfigListing struct {
	Allowed bool
	Nodes   []RelayConfigMetadata
}

const relayConfigColumns = "id,name,address,COALESCE(cert_sha256,'')"

func (node *RelayConfigMetadata) scanFields() []any {
	return []any{&node.ID, &node.Name, &node.Address, &node.CertSHA256}
}

func (s *Service) ListRelayConfigMetadata(ctx context.Context, account string) (RelayConfigListing, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return RelayConfigListing{}, err
	}
	defer tx.Rollback()

	allowed, err := readPersonalPermission(ctx, tx, account)
	result := RelayConfigListing{Allowed: allowed}
	if err != nil {
		return result, err
	}
	if !allowed {
		return result, tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+relayConfigColumns+" FROM account_relay_configs WHERE account_id=? ORDER BY id", account)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var node RelayConfigMetadata
		if err := rows.Scan(node.scanFields()...); err != nil {
			return result, err
		}
		result.Nodes = append(result.Nodes, node)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func (s *Service) ListRelayConfigs(ctx context.Context, actor auth.Actor) (wire.RelayConfigsResponse, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return wire.RelayConfigsResponse{}, err
	}
	defer tx.Rollback()

	if err := auth.RequireActive(ctx, tx, actor); err != nil {
		return wire.RelayConfigsResponse{}, err
	}
	revision, err := readRevision(ctx, tx)
	if err != nil {
		return wire.RelayConfigsResponse{}, err
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, "SELECT "+personalPermissionColumn+" FROM accounts WHERE id=?", actor.AccountID).Scan(&allowed); err != nil {
		return wire.RelayConfigsResponse{}, err
	}
	result := wire.RelayConfigsResponse{Rev: revision, Nodes: []wire.RelayConfig{}}
	if !allowed {
		return result, tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+relayConfigColumns+",access_key FROM account_relay_configs WHERE account_id=? ORDER BY id", actor.AccountID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var node RelayConfigMetadata
		var sealed []byte
		if err := rows.Scan(append(node.scanFields(), &sealed)...); err != nil {
			return wire.RelayConfigsResponse{}, err
		}
		key, err := s.cipher.Open(sealed, relayConfigAAD(actor.AccountID, node.ID))
		if err != nil || len(key) != sha256.Size {
			clear(key)
			return wire.RelayConfigsResponse{}, errors.New("cannot decode stored relay access key")
		}
		result.Nodes = append(result.Nodes, wire.RelayConfig{
			ID: node.ID, Name: node.Name, Address: node.Address, AccessKey: hex.EncodeToString(key), CertSHA256: node.CertSHA256,
		})
		clear(key)
	}
	if err := rows.Err(); err != nil {
		return wire.RelayConfigsResponse{}, err
	}
	return result, tx.Commit()
}

func relayConfigNotFound() error { return auth.Reject(wire.CodeNotFound, "找不到该中继节点") }

func relayConfigAAD(account, id string) []byte { return []byte("account-relay:" + account + ":" + id) }

func relayConfigAccess(ctx context.Context, db store.DBTX, account string) error {
	allowed, err := readPersonalPermission(ctx, db, account)
	if err != nil {
		return err
	}
	if !allowed {
		return auth.Reject(wire.CodeNotAllowed, "当前账号不能配置自托管中继")
	}
	return nil
}

func (s *Service) PutRelayConfig(ctx context.Context, actor auth.Actor, input RelayConfigInput) error {
	input.Name = strings.TrimSpace(input.Name)
	if !wire.ValidRelayConfigName(input.Name) {
		return auth.Reject(wire.CodeBadRequest, "请输入最多 40 个字符的中继名称")
	}
	address, err := wire.NormalizeRelayAddress(input.Address)
	if err != nil {
		return auth.Reject(wire.CodeBadRequest, "中继地址应为 tls://IP或域名:端口")
	}
	input.Address = address
	input.CertSHA256 = strings.TrimSpace(input.CertSHA256)
	if input.CertSHA256 != "" {
		input.CertSHA256 = strings.ToLower(strings.ReplaceAll(input.CertSHA256, ":", ""))
		if !wire.ValidRelaySHA256(input.CertSHA256) {
			return auth.Reject(wire.CodeBadRequest, "请输入完整的叶证书 SHA-256 指纹")
		}
	}
	var key []byte
	if raw := strings.ToLower(strings.TrimSpace(input.AccessKey)); raw != "" {
		if !wire.ValidRelaySHA256(raw) {
			return auth.Reject(wire.CodeBadRequest, "中继接入码须为 64 位十六进制")
		}
		key, _ = hex.DecodeString(raw)
		defer clear(key)
	}

	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := relayConfigAccess(ctx, tx, actor.AccountID); err != nil {
			return err
		}
		var saved RelayConfigMetadata
		if input.ID != "" {
			if !wire.ValidRelayConfigID(input.ID) {
				return relayConfigNotFound()
			}
			err := tx.QueryRowContext(ctx, "SELECT "+relayConfigColumns+" FROM account_relay_configs WHERE id=? AND account_id=?",
				input.ID, actor.AccountID).Scan(saved.scanFields()...)
			if errors.Is(err, sql.ErrNoRows) {
				return relayConfigNotFound()
			}
			if err != nil {
				return err
			}
			if len(key) == 0 && saved == input.RelayConfigMetadata {
				return nil
			}
		}
		if len(key) == 0 && saved.Address != input.Address {
			return auth.Reject(wire.CodeBadRequest, "新增节点或更换地址时须填写接入码")
		}
		var occupied bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_relay_configs WHERE account_id=? AND address=? AND id<>?)",
			actor.AccountID, input.Address, input.ID).Scan(&occupied); err != nil {
			return err
		}
		if occupied {
			return auth.Reject(wire.CodeBadRequest, "已配置此中继地址")
		}
		if input.ID == "" {
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM account_relay_configs WHERE account_id=?", actor.AccountID).Scan(&count); err != nil {
				return err
			}
			if count >= wire.MaxRelayConfigs {
				return auth.Reject(wire.CodeBadRequest, "每个账号最多配置 8 个自托管中继节点")
			}
			var token [16]byte
			if _, err := rand.Read(token[:]); err != nil {
				return err
			}
			input.ID = "rc_" + wire.EncodeB64U(token[:])
			_, err := tx.ExecContext(ctx, `INSERT INTO account_relay_configs (id,account_id,name,address,access_key,cert_sha256)
				VALUES (?,?,?,?,?,NULLIF(?,''))`, input.ID, actor.AccountID, input.Name, input.Address,
				s.cipher.Seal(key, relayConfigAAD(actor.AccountID, input.ID)), input.CertSHA256)
			if err != nil {
				return err
			}
		} else {
			var sealed []byte
			if len(key) != 0 {
				sealed = s.cipher.Seal(key, relayConfigAAD(actor.AccountID, input.ID))
			}
			if _, err := tx.ExecContext(ctx, `UPDATE account_relay_configs SET name=?,address=?,access_key=COALESCE(?,access_key),
				cert_sha256=NULLIF(?,'') WHERE id=? AND account_id=?`, input.Name, input.Address, sealed,
				input.CertSHA256, input.ID, actor.AccountID); err != nil {
				return err
			}
		}
		return s.recordRelayConfigChange(ctx, tx, actor, input.ID, "personal.relay.save")
	})
}

func (s *Service) DeleteRelayConfig(ctx context.Context, actor auth.Actor, id string) error {
	if !wire.ValidRelayConfigID(id) {
		return relayConfigNotFound()
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := relayConfigAccess(ctx, tx, actor.AccountID); err != nil {
			return err
		}
		deleted, err := tx.ExecContext(ctx, "DELETE FROM account_relay_configs WHERE id=? AND account_id=?", id, actor.AccountID)
		if err != nil {
			return err
		}
		count, err := deleted.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return relayConfigNotFound()
		}
		return s.recordRelayConfigChange(ctx, tx, actor, id, "personal.relay.delete")
	})
}

func (s *Service) recordRelayConfigChange(ctx context.Context, tx *sql.Tx, actor auth.Actor, id, action string) error {
	if err := (audit.Log{Clock: s.clock}).Write(ctx, tx, audit.Entry{
		ActorKind: "account", ActorID: actor.AccountID, Action: action, Target: id, IP: actor.IP,
	}); err != nil {
		return err
	}
	return s.relayConfigsChanged(ctx, tx, actor.AccountID)
}

func (s *Service) relayConfigsChanged(ctx context.Context, tx *sql.Tx, account string) error {
	revision, err := bumpRevision(ctx, tx)
	if err != nil {
		return err
	}
	return s.publishLinesChanged(ctx, tx, account, revision)
}
