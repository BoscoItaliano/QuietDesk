package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/store"
)

type Notification struct {
	AccountID     string
	DeviceUUID    string
	ExcludeDevice string
	Type          wire.EventType
	Data          any
}

type Publisher interface {
	Publish(context.Context, store.DBTX, Notification) error
}

const (
	watchInterval = 100 * time.Millisecond
	pageSize      = 256
)

type Stream struct {
	DB    *sql.DB
	Clock clock.Clock

	mu          sync.Mutex
	accounts    map[string]map[string]*subscription
	waiters     int
	watermark   int64
	cancelWatch context.CancelFunc
}

type subscription struct {
	count   int
	changed chan struct{}
}

func New(db *sql.DB, c clock.Clock) *Stream {
	return &Stream{DB: db, Clock: c, accounts: make(map[string]map[string]*subscription)}
}

// Publish stores a notification in the same transaction as its associated state change.
func (s *Stream) Publish(ctx context.Context, db store.DBTX, notice Notification) error {
	if notice.Type == wire.EventDirectoryChanged {
		var rev int64
		if err := db.QueryRowContext(ctx, `UPDATE accounts SET directory_rev=directory_rev+1
			WHERE id=? RETURNING directory_rev`, notice.AccountID).Scan(&rev); err != nil {
			return err
		}
		notice.Data = wire.RevisionEvent{Rev: rev}
	}
	if notice.Data == nil {
		notice.Data = struct{}{}
	}
	data, err := json.Marshal(notice.Data)
	if err != nil {
		return err
	}
	now := s.Clock.Now().Unix()
	if notice.ExcludeDevice != "" {
		_, err = db.ExecContext(ctx, `INSERT INTO events (account_id,device_uuid,type,data_json,created_at)
			SELECT account_id,uuid,?,?,? FROM devices
			WHERE account_id=? AND status='active' AND uuid<>?`,
			notice.Type, string(data), now, notice.AccountID, notice.ExcludeDevice)
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO events (account_id,device_uuid,type,data_json,created_at)
		VALUES (?,NULLIF(?,''),?,?,?)`, notice.AccountID, notice.DeviceUUID, notice.Type, string(data), now)
	return err
}

// PublishAccountPolicyChange queues one refresh per active account with devices.
func PublishAccountPolicyChange(ctx context.Context, tx *sql.Tx, publisher Publisher, change wire.PolicyChangedEvent) error {
	rows, err := tx.QueryContext(ctx, `SELECT a.id FROM accounts a
		WHERE a.status='active' AND EXISTS (SELECT 1 FROM devices d WHERE d.account_id=a.id AND d.status='active')`)
	if err != nil {
		return err
	}
	var recipients []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		recipients = append(recipients, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, account := range recipients {
		if err := publisher.Publish(ctx, tx, Notification{AccountID: account, Type: wire.EventPolicyChanged, Data: change}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Stream) Cleanup(ctx context.Context) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		_, err = Retain(ctx, tx, s.Clock.Now().Unix()-int64(settings.EventHours)*3600)
		return err
	})
}

func Retain(ctx context.Context, tx *sql.Tx, cutoff int64) (int64, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO event_watermarks (account_id,device_uuid,seq)
		SELECT account_id,COALESCE(device_uuid,''),MAX(seq) FROM events
		WHERE created_at<=? GROUP BY account_id,device_uuid
		ON CONFLICT (account_id,device_uuid) DO UPDATE SET seq=MAX(seq,excluded.seq)`, cutoff); err != nil {
		return 0, err
	}
	deleted, err := tx.ExecContext(ctx, `DELETE FROM events WHERE created_at<=?`, cutoff)
	if err != nil {
		return 0, err
	}
	return deleted.RowsAffected()
}

func (s *Stream) read(ctx context.Context, account, device string, cursor *int64) (wire.EventsResponse, error) {
	after := int64(0)
	if cursor != nil {
		after = *cursor
	}
	settings, err := config.Read(ctx, s.DB)
	if err != nil {
		return wire.EventsResponse{}, err
	}
	cutoff := s.Clock.Now().Unix() - int64(settings.EventHours)*3600
	rows, err := s.DB.QueryContext(ctx, `WITH recorded AS (
			SELECT seq,type,data_json,created_at FROM events
			WHERE account_id=?1 AND (device_uuid IS NULL OR device_uuid=?2)
		), head AS (
			SELECT MAX(current) AS current, MAX(expired) AS expired FROM (
				SELECT COALESCE(MAX(seq),0) AS current,
					COALESCE(MAX(CASE WHEN created_at<=?3 THEN seq END),0) AS expired FROM recorded
				UNION ALL
				SELECT seq,seq FROM event_watermarks WHERE account_id=?1 AND device_uuid IN ('',?2)
			)
		), receiver AS (
			SELECT EXISTS(SELECT 1 FROM devices d JOIN accounts a ON a.id=d.account_id
				WHERE d.uuid=?2 AND d.account_id=?1 AND d.status='active' AND a.status='active') AS active
		), page AS (
			SELECT e.seq,e.type,e.data_json FROM recorded e,receiver r
			WHERE ?4 AND e.seq>?5 AND e.created_at>?3
			AND (r.active OR e.type='account.signedOut'
				OR (e.type='device.revoked' AND json_extract(e.data_json,'$.uuid')=?2))
			ORDER BY e.seq LIMIT ?6
		)
		SELECT head.current,head.expired,receiver.active,page.seq,page.type,page.data_json FROM head CROSS JOIN receiver LEFT JOIN page ON 1 ORDER BY page.seq`,
		account, device, cutoff, cursor != nil, after, pageSize)
	if err != nil {
		return wire.EventsResponse{}, err
	}
	defer rows.Close()
	reply := wire.EventsResponse{Cursor: after, Events: []wire.Event{}}
	for rows.Next() {
		var head, expired int64
		var active bool
		var seq sql.NullInt64
		var eventType, data sql.NullString
		if err := rows.Scan(&head, &expired, &active, &seq, &eventType, &data); err != nil {
			return wire.EventsResponse{}, err
		}
		switch {
		case cursor == nil:
			reply.Cursor = head
		case (after < expired || after > head) && (active || !seq.Valid):
			return wire.EventsResponse{Cursor: head, Reset: true}, nil
		case seq.Valid:
			reply.Cursor = seq.Int64
			reply.Events = append(reply.Events, wire.Event{Seq: seq.Int64, Type: wire.EventType(eventType.String), Data: json.RawMessage(data.String)})
		}
	}
	return reply, rows.Err()
}

func (s *Stream) Poll(ctx context.Context, account, device string, cursor *int64, wait time.Duration) (wire.EventsResponse, error) {
	if wait == 0 || cursor == nil {
		return s.read(ctx, account, device, cursor)
	}
	sub, leave := s.subscribe(account, device)
	defer leave()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		s.mu.Lock()
		changed := sub.changed
		s.mu.Unlock()
		response, err := s.read(ctx, account, device, cursor)
		if err != nil || response.Reset || len(response.Events) > 0 {
			return response, err
		}
		select {
		case <-changed:
		case <-timer.C:
			return response, nil
		case <-ctx.Done():
			return wire.EventsResponse{}, ctx.Err()
		}
	}
}

func (s *Stream) Waiting() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waiters
}

func (s *Stream) subscribe(account, device string) (*subscription, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiters == 0 {
		ctx, cancel := context.WithCancel(context.Background())
		s.cancelWatch = cancel
		go s.watch(ctx)
	}
	devices := s.accounts[account]
	if devices == nil {
		devices = make(map[string]*subscription)
		s.accounts[account] = devices
	}
	sub := devices[device]
	if sub == nil {
		sub = &subscription{changed: make(chan struct{})}
		devices[device] = sub
	}
	sub.count++
	s.waiters++
	return sub, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		sub.count--
		s.waiters--
		if sub.count == 0 {
			delete(devices, device)
			if len(devices) == 0 {
				delete(s.accounts, account)
			}
		}
		if s.waiters == 0 {
			s.cancelWatch()
		}
	}
}

// WakeDevice is a post-commit hint for latency-sensitive incoming sessions.
// Poll still checks the receiver and cursor in the DB. Leave the shared
// watermark untouched so other commits and other processes cannot be skipped.
func (s *Stream) WakeDevice(account, device string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub := s.accounts[account][device]; sub != nil {
		sub.wake()
	}
}

// Caller holds Stream.mu.
func (sub *subscription) wake() {
	close(sub.changed)
	sub.changed = make(chan struct{})
}

// Watching committed rows keeps transaction rollbacks invisible even when callers publish before commit.
func (s *Stream) watch(ctx context.Context) {
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.wakeCommittedAccounts(ctx)
		}
	}
}

func (s *Stream) wakeCommittedAccounts(ctx context.Context) {
	s.mu.Lock()
	last := s.watermark
	s.mu.Unlock()
	rows, err := s.DB.QueryContext(ctx, `SELECT account_id,MAX(seq) FROM events WHERE seq>? GROUP BY account_id`, last)
	if err != nil {
		return
	}
	defer rows.Close()
	changed := map[string]int64{}
	for rows.Next() {
		var account string
		var seq int64
		if rows.Scan(&account, &seq) != nil {
			return
		}
		changed[account] = seq
	}
	if rows.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for account, seq := range changed {
		s.watermark = max(s.watermark, seq)
		for _, sub := range s.accounts[account] {
			sub.wake()
		}
	}
}
