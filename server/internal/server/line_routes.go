package server

import (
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
	mux.Handle("POST "+base+"/{line}/enroll", s.Guard.Device(http.HandlerFunc(s.enrollLine)))
	mux.Handle("POST "+base+"/{line}/node", s.Guard.Device(http.HandlerFunc(s.reportLineNode)))
	if s.options.LinesContext != nil {
		go s.Lines.Run()
	}
}

func (s *Services) listLines(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.DeviceActor(r.Context())
	result, err := s.Lines.List(r.Context(), actor)
	s.reply(w, http.StatusOK, result, err)
}

func (s *Services) enrollLine(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("line")
	if id != lines.Platform {
		httpx.Error(w, wire.CodeNotFound, "找不到该线路")
		return
	}
	if !signedEmpty(r) {
		s.reply(w, 0, nil, badRequest())
		return
	}
	ctx := r.Context()
	settings, err := config.Read(ctx, s.db)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	if wait := s.Limiter.Allow(ratelimit.Key{Scope: "line-enroll-" + id, Value: actor.DeviceUUID}, settings.Limits.Enrollment); wait > 0 {
		s.reply(w, 0, nil, auth.Limited(wait))
		return
	}
	result, err := s.Lines.Enroll(ctx, actor)
	s.reply(w, http.StatusOK, result, err)
}

func (s *Services) reportLineNode(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("line") != lines.Platform {
		httpx.Error(w, wire.CodeNotFound, "找不到该线路")
		return
	}
	ctx := r.Context()
	var request wire.LineNodeRequest
	if httpx.DecodeJSON(auth.RequestBody(ctx), &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	result, err := s.Lines.ReportNode(ctx, actor, request)
	s.reply(w, http.StatusOK, result, err)
}
