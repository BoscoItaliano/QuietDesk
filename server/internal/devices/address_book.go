package devices

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

const addressBookPageSize = 64

func (s *Service) PullAddressBook(ctx context.Context, actor auth.Actor, req wire.AddressBookPullRequest) (wire.AddressBookPage, error) {
	if req.After < 0 || !s.addressBookScopeMatches(actor, req.Scope) {
		return wire.AddressBookPage{}, badAddressBook()
	}
	page := wire.AddressBookPage{Entries: []wire.AddressBookEntry{}, Cursor: req.After}
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		head, err := addressBookHead(ctx, tx, actor.AccountID)
		if err != nil {
			return err
		}
		if page.Cursor > head {
			page.Cursor, page.Reset = 0, true
		}
		rows, err := tx.QueryContext(ctx, `SELECT ref_kind,ref_id,version,deleted,value_json
			FROM address_book_entries WHERE account_id=? AND version>? ORDER BY version LIMIT ?`,
			actor.AccountID, page.Cursor, addressBookPageSize+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Entries) == addressBookPageSize {
				page.More = true
				break
			}
			var entry wire.AddressBookEntry
			var value []byte
			if err := rows.Scan(&entry.Ref.Kind, &entry.Ref.ID, &entry.Version, &entry.Deleted, &value); err != nil {
				return err
			}
			if err := json.Unmarshal(value, &entry.Value); err != nil {
				return err
			}
			page.Entries = append(page.Entries, entry)
			page.Cursor = entry.Version
		}
		return rows.Err()
	})
	return page, err
}

func (s *Service) WriteAddressBook(ctx context.Context, actor auth.Actor, req wire.AddressBookWriteRequest) (wire.AddressBookWriteReply, error) {
	var reply wire.AddressBookWriteReply
	if !s.addressBookScopeMatches(actor, req.Scope) || !validAddressBookWrite(req) {
		return reply, badAddressBook()
	}
	encoded, err := json.Marshal(req)
	if err != nil {
		return reply, err
	}
	hash := sha256.Sum256(encoded)
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		account := actor.AccountID
		entry, err := addressBookReceipt(ctx, tx, account, req.MutationID, hash[:])
		if err != nil || entry != nil {
			reply.Applied = entry
			return err
		}
		current := wire.AddressBookEntry{Ref: req.Ref}
		var value []byte
		err = tx.QueryRowContext(ctx, `SELECT version,deleted,value_json FROM address_book_entries
			WHERE account_id=? AND ref_kind=? AND ref_id=?`, account, req.Ref.Kind, req.Ref.ID).
			Scan(&current.Version, &current.Deleted, &value)
		if err == nil {
			if err := json.Unmarshal(value, &current.Value); err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if req.BaseVersion != current.Version {
			reply.Conflict = &wire.AddressBookConflict{Current: current, Proposed: req}
			return nil
		}
		if current.Version == 0 {
			if err := requireAddressBookDevice(ctx, tx, account, req.Ref); err != nil {
				return err
			}
		}
		entry = &current
		entry.Deleted = req.Delete
		if req.Value != nil {
			if err := requireAddressBookGroup(ctx, tx, account, req.Value.GroupID); err != nil {
				return err
			}
			entry.Value = *req.Value
		}
		head, err := addressBookHead(ctx, tx, account)
		if err != nil {
			return err
		}
		entry.Version = head + 1
		value, err = json.Marshal(entry.Value)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO address_book_entries(account_id,ref_kind,ref_id,version,deleted,value_json)
			VALUES(?,?,?,?,?,?) ON CONFLICT(account_id,ref_kind,ref_id) DO UPDATE
			SET version=excluded.version,deleted=excluded.deleted,value_json=excluded.value_json`,
			account, req.Ref.Kind, req.Ref.ID, entry.Version, entry.Deleted, value); err != nil {
			return err
		}
		saved, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO address_book_receipts(account_id,mutation_id,request_hash,entry_json)
			VALUES(?,?,?,?)`, account, req.MutationID, hash[:], saved)
		reply.Applied = entry
		return err
	})
	return reply, err
}

func addressBookHead(ctx context.Context, tx *sql.Tx, account string) (int64, error) {
	var head int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM address_book_entries WHERE account_id=?`, account).Scan(&head)
	return head, err
}

func addressBookReceipt(ctx context.Context, tx *sql.Tx, account, mutation string, hash []byte) (*wire.AddressBookEntry, error) {
	var previous, encoded []byte
	err := tx.QueryRowContext(ctx, `SELECT request_hash,entry_json FROM address_book_receipts
		WHERE account_id=? AND mutation_id=?`, account, mutation).Scan(&previous, &encoded)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case !bytes.Equal(hash, previous):
		return nil, badAddressBook()
	}
	var entry wire.AddressBookEntry
	if err := json.Unmarshal(encoded, &entry); err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Service) addressBookScopeMatches(actor auth.Actor, scope wire.AddressBookScope) bool {
	return scope.AccountID == actor.AccountID && scope.ServerID == s.ServerID
}

func badAddressBook() error { return auth.Reject(wire.CodeBadRequest, "个人地址簿请求无效") }

func validAddressBookWrite(req wire.AddressBookWriteRequest) bool {
	if !wire.ValidDeviceUUID(req.Ref.ID) || !wire.ValidDeviceUUID(req.MutationID) || req.BaseVersion < 0 {
		return false
	}
	switch req.Ref.Kind {
	case wire.DeviceReferencePersonal, wire.DeviceReferenceMachine, wire.AddressBookGroup:
	default:
		return false
	}
	value := req.Value
	if req.Delete {
		return value == nil && req.BaseVersion > 0
	}
	if value == nil {
		return false
	}
	if req.Ref.Kind == wire.AddressBookGroup {
		return validAddressBookName(value.Name) && value.Alias == "" &&
			value.GroupID == "" && len(value.Tags) == 0 && !value.Pinned
	}
	if value.Name != "" || (value.Alias != "" && !validAddressBookName(value.Alias)) ||
		(value.GroupID != "" && !wire.ValidDeviceUUID(value.GroupID)) || len(value.Tags) > 16 {
		return false
	}
	seen := make(map[string]bool, len(value.Tags))
	for _, tag := range value.Tags {
		if !validAddressBookName(tag) || seen[tag] {
			return false
		}
		seen[tag] = true
	}
	return true
}

func validAddressBookName(name string) bool {
	return wire.ValidDeviceName(name) && strings.TrimSpace(name) != ""
}

func requireAddressBookDevice(ctx context.Context, tx *sql.Tx, account string, ref wire.DeviceReference) error {
	var query string
	switch ref.Kind {
	case wire.DeviceReferencePersonal:
		query = `SELECT 1 FROM devices WHERE account_id=? AND uuid=? AND status='active'`
	case wire.DeviceReferenceMachine:
		query = `SELECT 1 FROM managed_machines WHERE account_id=? AND id=? AND state='bound'`
	case wire.AddressBookGroup:
		return nil
	}
	return requireAddressBookReference(ctx, tx, query, account, ref.ID)
}

func requireAddressBookGroup(ctx context.Context, tx *sql.Tx, account, id string) error {
	if id == "" {
		return nil
	}
	return requireAddressBookReference(ctx, tx,
		`SELECT 1 FROM address_book_entries WHERE account_id=? AND ref_id=? AND ref_kind='group'`, account, id)
}

func requireAddressBookReference(ctx context.Context, tx *sql.Tx, query, account, id string) error {
	var found int
	err := tx.QueryRowContext(ctx, query, account, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Reject(wire.CodeNotFound, "地址簿引用不存在")
	}
	return err
}
