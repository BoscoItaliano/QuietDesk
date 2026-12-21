package presence

import (
	"context"
	"database/sql"
	"log"
	"slices"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/store"
)

// Online is the subset of a presence report needed for a cross-account route.
type Online struct {
	Sharing       bool
	AccountDirect bool
	LAN           []string
	Port          uint16
	IDConnect     bool
	Relay         *wire.RelayPresence
	Lines         []wire.PresenceLine
}

type Lookup func(account, device string, epoch int64) (Online, bool)

// ForgetRelay withdraws only the retired registration. The device itself,
// its listener and other routes remain online. A reused node ID must wait
// for a fresh report before viewers can obtain a ticket.
func (s *Service) ForgetRelay(ctx context.Context, id string, notify bool) {
	var affected []member
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, report := range s.observations {
		relay := report.state.Relay
		if relay == nil {
			continue
		}
		if relay.Node == id {
			report.state.Relay = nil
			if notify && report.online(s.clock.Now()) {
				affected = append(affected, key)
			}
		} else if i := slices.Index(relay.Additional, id); i >= 0 {
			updated := *relay
			updated.Additional = slices.Delete(slices.Clone(relay.Additional), i, i+1)
			report.state.Relay = &updated
		} else {
			continue
		}
		s.observations[key] = report
	}
	if len(affected) > 0 {
		s.notifyRetiredLocked(ctx, id, affected, true)
	}
}

// Withdrawal survives notification failure. Only committed resets suppress retries.
func (s *Service) notifyRetiredLocked(parent context.Context, id string, affected []member, directory bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	var sent []member
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		changed := map[string]bool{}
		for _, key := range affected {
			var valid bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE uuid=? AND account_id=? AND status='active' AND presence_epoch=?)`, key.uuid, key.account, s.observations[key].epoch).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				continue
			}
			if err := s.events.Publish(ctx, tx, events.Notification{AccountID: key.account, DeviceUUID: key.uuid, Type: wire.EventPolicyChanged, Data: wire.PolicyChangedEvent{RelayReset: true}}); err != nil {
				return err
			}
			sent = append(sent, key)
			if directory && !changed[key.account] {
				if err := s.changed(ctx, tx, key.account); err != nil {
					return err
				}
				changed[key.account] = true
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("relay registration reset: %v", err)
		return
	}
	now := s.clock.Now()
	for _, key := range sent {
		o := s.observations[key]
		if o.resets == nil {
			o.resets = make(map[string]time.Time)
		}
		for node, at := range o.resets {
			if !now.Before(at.Add(5 * time.Minute)) {
				delete(o.resets, node)
			}
		}
		o.resets[id] = now
		s.observations[key] = o
	}
}

// WithOnline holds current presence stable while a caller commits a short database operation.
func (s *Service) WithOnline(operation func(Lookup) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.clock.Now()
	return operation(func(account, device string, epoch int64) (Online, bool) {
		report, ok := s.observations[member{account, device}]
		if !ok || report.epoch != epoch || !report.online(now) {
			return Online{}, false
		}
		state := report.state
		return Online{
			Sharing: state.Sharing, AccountDirect: state.AccountDirect, LAN: slices.Clone(state.LAN), Port: uint16(state.Port),
			IDConnect: state.IDConnect != nil && state.IDConnect.Accept,
			Relay:     state.Relay, Lines: slices.Clone(state.Lines),
		}, true
	})
}
