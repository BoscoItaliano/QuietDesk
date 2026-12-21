package presence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/store"
)

const OnlineLifetime = 90 * time.Second
const persistInterval = 30 * time.Second

type member struct {
	account string
	uuid    string
}

type observation struct {
	resets    map[string]time.Time
	state     wire.PresenceRequest
	seen      time.Time
	persisted time.Time
	ip        string
	epoch     int64
}

func (o observation) online(now time.Time) bool {
	return now.Before(o.seen.Add(OnlineLifetime))
}

type Service struct {
	db           *sql.DB
	clock        clock.Clock
	events       events.Publisher
	mu           sync.RWMutex
	observations map[member]observation
}

func New(db *sql.DB, c clock.Clock, events events.Publisher) *Service {
	return &Service{db: db, clock: c, events: events, observations: make(map[member]observation)}
}

func normalize(request wire.PresenceRequest) (wire.PresenceRequest, error) {
	bad := auth.Reject(wire.CodeBadRequest, "在线状态字段无效")
	if request.Port < 0 || request.Port > 65535 || (request.Sharing && request.Port == 0) ||
		request.NativeDeviceID != "" && !wire.ValidDeviceUUID(request.NativeDeviceID) ||
		len(request.LAN) > 4 || len(request.Lines) > wire.MaxLines || !devices.ValidUpdateMetadata(request.AppVersion, request.Caps) {
		return wire.PresenceRequest{}, bad
	}
	if r := request.Relay; r != nil {
		if !r.Valid() {
			return wire.PresenceRequest{}, bad
		}
		copy := *r
		copy.Additional = slices.Clone(r.Additional)
		request.Relay = &copy
	}
	if request.PublicDirect != nil {
		endpoint, valid := request.PublicDirect.Canonical()
		if !valid {
			return wire.PresenceRequest{}, bad
		}
		if request.Sharing && request.AccountDirect {
			request.PublicDirect = &endpoint
		} else {
			request.PublicDirect = nil
		}
	}
	lan := make([]string, 0, len(request.LAN))
	for _, raw := range request.LAN {
		ip, err := netip.ParseAddr(raw)
		if err != nil || ip.Zone() != "" || !ip.Unmap().IsGlobalUnicast() {
			return wire.PresenceRequest{}, bad
		}
		lan = append(lan, ip.Unmap().String())
	}
	slices.Sort(lan)
	request.LAN = slices.Compact(lan)
	request.Caps = append([]string{}, request.Caps...)
	slices.Sort(request.Caps)
	request.Caps = slices.Compact(request.Caps)
	// Preserve the distinction between omitted legacy reports and an explicit empty set.
	request.Lines = slices.Clone(request.Lines)
	for i := range request.Lines {
		line := &request.Lines[i]
		ip, err := netip.ParseAddr(line.IP)
		if !wire.ValidLineID(line.Line) || len(line.State) > 64 || strings.ContainsFunc(line.State, unicode.IsControl) ||
			line.LatencyMs < 0 || line.LatencyMs > wire.MaxLineLatencyMs ||
			(line.IP != "" && (err != nil || ip.Zone() != "" || !ip.Unmap().IsGlobalUnicast())) {
			return wire.PresenceRequest{}, bad
		}
		if line.IP != "" {
			line.IP = ip.Unmap().String()
		}
	}
	slices.SortFunc(request.Lines, func(a, b wire.PresenceLine) int { return strings.Compare(a.Line, b.Line) })
	for i := 1; i < len(request.Lines); i++ {
		if request.Lines[i-1].Line == request.Lines[i].Line {
			return wire.PresenceRequest{}, bad
		}
	}
	return request, nil
}

func (s *Service) Report(ctx context.Context, actor auth.Actor, request wire.PresenceRequest) (int64, error) {
	state, err := normalize(request)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	key := member{actor.AccountID, actor.DeviceUUID}
	before, exists := s.observations[key]
	next := observation{state: state, seen: now, ip: actor.IP}
	var retired string
	var revision int64
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT presence_epoch FROM devices WHERE uuid=?`, actor.DeviceUUID).Scan(&next.epoch); err != nil {
			return err
		}
		sameEpoch := exists && before.epoch == next.epoch
		if sameEpoch {
			next.persisted = before.persisted
			next.resets = before.resets
		}
		if r := next.state.Relay; r != nil {
			enabled := func(id string) (bool, error) {
				var ok bool
				err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM relay_nodes WHERE id=? AND enabled=1)", id).Scan(&ok)
				return ok, err
			}
			if ok, err := enabled(r.Node); err != nil {
				return err
			} else if !ok {
				retired = r.Node
				next.state.Relay = nil
			} else {
				kept := r.Additional[:0]
				for _, id := range r.Additional {
					if valid, err := enabled(id); err != nil {
						return err
					} else if valid {
						kept = append(kept, id)
					}
				}
				if len(kept) == 0 {
					kept = nil
				}
				r.Additional = kept
			}
		}
		expired := sameEpoch && !before.online(now)
		if expired {
			if err := (audit.Log{Clock: s.clock}).OrganizationOffline(ctx, tx, key.uuid, before.seen); err != nil {
				return err
			}
			if err := s.changed(ctx, tx, actor.AccountID); err != nil {
				return err
			}
		}
		if !sameEpoch || expired || presenceChanged(before.state, next.state) {
			caps, err := json.Marshal(state.Caps)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET app_version=?,caps_json=?,
				native_device_id=COALESCE(NULLIF(?,''),native_device_id) WHERE uuid=?`,
				state.AppVersion, string(caps), state.NativeDeviceID, actor.DeviceUUID); err != nil {
				return err
			}
			if err := s.changed(ctx, tx, actor.AccountID); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT directory_rev FROM accounts WHERE id=?`, actor.AccountID).Scan(&revision)
	})
	if err == nil {
		s.observations[key] = next
		if retired != "" && !now.Before(next.resets[retired].Add(5*time.Minute)) {
			s.notifyRetiredLocked(ctx, retired, []member{key}, false)
		}
	}
	return revision, err
}

func presenceChanged(before, next wire.PresenceRequest) bool {
	if before.NativeDeviceID != next.NativeDeviceID || before.Sharing != next.Sharing || before.Port != next.Port ||
		before.UDP != next.UDP || before.AccountDirect != next.AccountDirect || before.AppVersion != next.AppVersion ||
		!slices.Equal(before.LAN, next.LAN) || !slices.Equal(before.Caps, next.Caps) ||
		!reflect.DeepEqual(before.Relay, next.Relay) || !reflect.DeepEqual(before.IDConnect, next.IDConnect) ||
		!reflect.DeepEqual(before.PublicDirect, next.PublicDirect) {
		return true
	}
	if len(before.Lines) != len(next.Lines) ||
		(before.Lines == nil) != (next.Lines == nil) && slices.Contains(next.Caps, wire.CapPublicNodes) {
		return true
	}
	for i := range before.Lines {
		a, b := before.Lines[i], next.Lines[i]
		if a.Line != b.Line || a.IP != b.IP || a.State != b.State {
			return true
		}
		if (a.LatencyMs == 0) != (b.LatencyMs == 0) {
			return true
		}
		if a.LatencyMs > 0 {
			diff := a.LatencyMs - b.LatencyMs
			if diff < 0 {
				diff = -diff
			}
			if diff >= 25 && diff*10 >= 3*max(a.LatencyMs, b.LatencyMs) {
				return true
			}
		}
	}
	return bestPlatformLine(before.Lines) != bestPlatformLine(next.Lines)
}

func bestPlatformLine(items []wire.PresenceLine) string {
	bestID := ""
	bestMs := 0
	for _, item := range items {
		if !wire.IsPlatformLineID(item.Line) || item.State != "running" || item.LatencyMs <= 0 {
			continue
		}
		if bestID == "" || item.LatencyMs < bestMs {
			bestID, bestMs = item.Line, item.LatencyMs
		}
	}
	return bestID
}

func (s *Service) changed(ctx context.Context, tx *sql.Tx, account string) error {
	return s.events.Publish(ctx, tx, events.Notification{AccountID: account, Type: wire.EventDirectoryChanged})
}

// Sweep expires and persists state under the same lock used by Report and Directory.
func (s *Service) Sweep(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	old := make(map[member]observation)
	for key, o := range s.observations {
		if !o.online(now) || !now.Before(o.persisted.Add(persistInterval)) {
			old[key] = o
		}
	}
	if len(old) == 0 {
		return nil
	}
	removed := make(map[member]bool)
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		for key, o := range old {
			var epoch int64
			err := tx.QueryRowContext(ctx, `SELECT presence_epoch FROM devices
				WHERE uuid=? AND account_id=? AND status='active'`, key.uuid, key.account).Scan(&epoch)
			switch {
			case err != nil && !errors.Is(err, sql.ErrNoRows):
				return err
			case errors.Is(err, sql.ErrNoRows) || epoch != o.epoch:
				removed[key] = true
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET last_seen_at=?,last_ip=? WHERE uuid=?`,
				o.seen.Unix(), o.ip, key.uuid); err != nil {
				return err
			}
			if !o.online(now) {
				if err := (audit.Log{Clock: s.clock}).OrganizationOffline(ctx, tx, key.uuid, o.seen); err != nil {
					return err
				}
				if err := s.changed(ctx, tx, key.account); err != nil {
					return err
				}
				removed[key] = true
			}
		}
		return nil
	})
	if err == nil {
		for key, o := range old {
			if removed[key] {
				delete(s.observations, key)
				continue
			}
			o.persisted = now
			s.observations[key] = o
		}
	}
	return err
}

func (s *Service) IsOnline(account, uuid string, epoch int64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.observations[member{account, uuid}]
	return ok && item.epoch == epoch && item.online(s.clock.Now())
}
