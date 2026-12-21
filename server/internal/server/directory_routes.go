package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/sessions"
	"quietdesk/server/internal/store"
)

func (s *Services) mountDirectory(mux *http.ServeMux) {
	mux.Handle("GET "+wire.APIPrefix+"/devices", s.Guard.Device(http.HandlerFunc(s.directory)))
	mux.Handle("POST "+wire.APIPrefix+"/presence", s.Guard.Device(http.HandlerFunc(s.reportPresence)))
	mux.Handle("GET "+wire.APIPrefix+"/events", s.Guard.Device(http.HandlerFunc(s.pollEvents)))
	mux.Handle("POST "+wire.APIPrefix+"/audit/sessions", s.Guard.Device(http.HandlerFunc(s.auditSession)))
}

func (s *Services) startDirectory(ctx context.Context) {
	if ctx == nil {
		return
	}
	go func() {
		expiry := time.NewTicker(time.Second)
		defer expiry.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-expiry.C:
				if err := s.Devices.SweepManagedMachines(ctx); err != nil && ctx.Err() == nil && s.logger != nil {
					s.logger.Error("managed machine sweep failed")
				}
				if err := s.Presence.Sweep(ctx); err != nil && ctx.Err() == nil && s.logger != nil {
					s.logger.Error("presence sweep failed")
				}
			}
		}
	}()
}

func (s *Services) startOrganizationNotices(ctx context.Context) {
	if ctx == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.Organizations.DeliverNotice(ctx, s.Mail); err != nil && ctx.Err() == nil && s.logger != nil {
					s.logger.Warn("organization notice delivery failed")
				}
			}
		}
	}()
}

func (s *Services) directory(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.DeviceActor(r.Context())
	reply, err := s.Presence.Directory(r.Context(), actor)
	if r.URL.Query().Get(wire.LinuxDevicesQuery) != "1" {
		reply.Devices = slices.DeleteFunc(reply.Devices, func(device wire.DirectoryDevice) bool {
			return device.Platform == wire.PlatformLinux
		})
	}
	s.reply(w, http.StatusOK, reply, err)
}

func (s *Services) reportPresence(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var report wire.PresenceRequest
	if httpx.DecodeJSON(auth.RequestBody(ctx), &report) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	settings, err := config.Read(ctx, s.db)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	revision, err := s.Presence.Report(ctx, actor, report)
	s.reply(w, http.StatusOK, wire.PresenceResponse{OK: true, Interval: settings.Policy.PresenceInterval, Rev: revision}, err)
}

func (s *Services) pollEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor, _ := auth.DeviceActor(ctx)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	cursors, waits := query["cursor"], query["wait"]
	if len(cursors) > 1 || len(waits) > 1 {
		s.reply(w, 0, nil, badRequest())
		return
	}
	var cursor *int64
	if len(cursors) == 1 {
		value, err := strconv.ParseInt(cursors[0], 10, 64)
		if err != nil || value < 0 {
			s.reply(w, 0, nil, badRequest())
			return
		}
		cursor = &value
	}
	var wait time.Duration
	if len(waits) == 1 {
		seconds, err := strconv.ParseInt(waits[0], 10, 64)
		if err != nil || seconds < 0 {
			s.reply(w, 0, nil, badRequest())
			return
		}
		wait = time.Duration(min(seconds, 25)) * time.Second
	}
	reply, err := s.EventStream.Poll(ctx, actor.AccountID, actor.DeviceUUID, cursor, wait)
	if errors.Is(err, context.Canceled) {
		httpx.Error(w, wire.CodeUnavailable, "服务暂不可用")
		return
	}
	if query.Get(wire.LinuxDevicesQuery) != "1" {
		reply.Events = slices.DeleteFunc(reply.Events, linuxDeviceEvent)
	}
	s.reply(w, http.StatusOK, reply, err)
}

func linuxDeviceEvent(event wire.Event) bool {
	switch event.Type {
	case wire.EventNewDevice, wire.EventDeviceApproval:
		var details struct {
			Platform string `json:"platform"`
		}
		return json.Unmarshal(event.Data, &details) == nil && details.Platform == wire.PlatformLinux
	default:
		return false
	}
}

func (s *Services) auditSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var request wire.SessionAuditRequest
	if httpx.DecodeJSON(auth.RequestBody(ctx), &request) != nil || !validSessionReport(request) {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	log := audit.Log{Clock: s.ring.Clock}
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		var peerInAccount bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE uuid=? AND account_id=?)`,
			request.Peer, actor.AccountID).Scan(&peerInAccount); err != nil {
			return err
		}
		if !peerInAccount {
			return auth.Reject(wire.CodeNotFound, "设备不存在")
		}
		if err := log.Write(ctx, tx, audit.Entry{ActorKind: "device", ActorID: actor.DeviceUUID,
			Action: "session.report", Target: request.Peer, IP: actor.IP, Detail: map[string]any{
				"role": request.Role, "mode": request.Mode, "route": request.Route,
				"startedAt": request.StartedAt, "endedAt": request.EndedAt,
				"result": request.Result, "reason": request.Reason,
			}}); err != nil {
			return err
		}
		return sessions.RecordAccountReport(ctx, tx, actor.AccountID, actor.DeviceUUID, request, s.ring.Clock.Now().Unix())
	})
	s.reply(w, http.StatusOK, wire.OKResponse{OK: true}, err)
}

func validSessionReport(r wire.SessionAuditRequest) bool {
	return wire.ValidDeviceUUID(r.Peer) && (r.Role == "viewer" || r.Role == "host") &&
		r.Mode == "account" && r.ValidRoute() && (r.Traffic == nil || r.Traffic.Normalize()) &&
		r.StartedAt > 0 && r.EndedAt >= r.StartedAt &&
		(r.Result == "ok" || r.Result == "failed" || r.Result == "denied") &&
		len(r.Reason) <= 256 && !strings.ContainsFunc(r.Reason, unicode.IsControl)
}
