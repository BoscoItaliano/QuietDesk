package server

import (
	"context"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/ratelimit"
)

func (s *Services) mountLines(mux *http.ServeMux) {
	base := wire.APIPrefix + "/lines"
	mux.Handle("GET "+base, s.Guard.Device(http.HandlerFunc(s.listLines)))
	mux.Handle("GET "+wire.APIPrefix+"/relay-configs", s.Guard.Device(http.HandlerFunc(s.listRelayConfigs)))
	mux.Handle("POST "+base+"/{line}/enroll", s.Guard.Device(http.HandlerFunc(s.enrollLine)))
	mux.Handle("POST "+base+"/{line}/node", s.Guard.Device(http.HandlerFunc(s.reportLineNode)))
	mux.Handle("POST "+base+"/{line}/usage", s.Guard.Device(http.HandlerFunc(s.reportPublicUsage)))
	if s.options.Lifecycle != nil {
		go s.Lines.Run()
	}
}

func (s *Services) reportPublicUsage(w http.ResponseWriter, r *http.Request) {
	req := wire.PublicDERPUsageRequest{Bytes: -1}
	if httpx.DecodeJSON(auth.RequestBody(r.Context()), &req) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(r.Context())
	err := s.Lines.RecordDERPUsage(r.Context(), actor, r.PathValue("line"), req)
	s.reply(w, http.StatusOK, wire.OKResponse{OK: true}, err)
}

func (s *Services) listLines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor, _ := auth.DeviceActor(ctx)
	result, err := s.Lines.List(ctx, actor)
	if err == nil {
		if settings, e := config.Read(ctx, s.db); e == nil && settings.PlatformRelayList && settings.PlatformRelay {
			if nodes, e := s.Relay.List(ctx); e == nil {
				now := s.Relay.Ring.Clock.Now()
				for _, n := range nodes[:min(len(nodes), wire.MaxPlatformRelays)] {
					state := n.State(now)
					if state != "ready" && state != "disabled" {
						state = "unavailable"
					}
					result.PlatformRelays = append(result.PlatformRelays, wire.PlatformRelayNode{ID: n.ID, Name: n.Name, Region: n.Region, State: state})
				}
			}
		}
	}
	if ctx.Err() == context.Canceled {
		return
	}
	s.reply(w, http.StatusOK, result, err)
}

func (s *Services) listRelayConfigs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if len(auth.RequestBody(r.Context())) != 0 {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(r.Context())
	result, err := s.Lines.ListRelayConfigs(r.Context(), actor)
	s.reply(w, http.StatusOK, result, err)
}

func (s *Services) enrollLine(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("line")
	ctx := r.Context()
	actor, _ := auth.DeviceActor(ctx)
	instanceID, isPlatformInstance := wire.PlatformInstanceID(id)
	scope := "line-enroll-platform"
	switch {
	case id == lines.Platform:
	case isPlatformInstance:
		scope = "line-enroll-platform:" + instanceID
	default:
		kind, err := s.Lines.PersonalKind(ctx, actor, id)
		if err != nil {
			s.reply(w, 0, nil, err)
			return
		}
		scope = "line-enroll-personal-" + kind
	}
	if !signedEmpty(r) {
		s.reply(w, 0, nil, badRequest())
		return
	}
	settings, err := config.Read(ctx, s.db)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	if wait := s.Limiter.Allow(ratelimit.Key{Scope: scope, Value: actor.DeviceUUID}, settings.Limits.Enrollment); wait > 0 {
		s.reply(w, 0, nil, auth.Limited(wait))
		return
	}
	var result wire.LineEnrollResponse
	switch {
	case id == lines.Platform:
		result, err = s.Lines.Enroll(ctx, actor)
	case isPlatformInstance:
		result, err = s.Lines.EnrollInstance(ctx, actor, instanceID)
	default:
		result, err = s.Lines.EnrollPersonal(ctx, actor, id)
	}
	s.reply(w, http.StatusOK, result, err)
}

func (s *Services) reportLineNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("line")
	ctx := r.Context()
	var request wire.LineNodeRequest
	if httpx.DecodeJSON(auth.RequestBody(ctx), &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	if id == lines.Platform {
		result, err := s.Lines.ReportNode(ctx, actor, request)
		s.reply(w, http.StatusOK, result, err)
		return
	}
	if instanceID, ok := wire.PlatformInstanceID(id); ok {
		result, err := s.Lines.ReportInstanceNode(ctx, actor, instanceID, request)
		s.reply(w, http.StatusOK, result, err)
		return
	}
	result, err := s.Lines.ReportPersonalNode(ctx, actor, id, request)
	s.reply(w, http.StatusOK, result, err)
}
