package server

import (
	"context"
	"net/http"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
)

func (s *Services) startAbuse(ctx context.Context) {
	if ctx == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if err := s.Abuse.ExpireAccountBans(ctx); err != nil && ctx.Err() == nil && s.logger != nil {
				s.logger.Error("account ban expiry failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Services) publicLimit(r *http.Request) error {
	blocked, err := s.Abuse.IPBlocked(r.Context(), s.options.Proxy.SourceIP(r))
	if err != nil || !blocked {
		return err
	}
	settings, err := config.Read(r.Context(), s.db)
	if err != nil {
		return err
	}
	limit := settings.Limits.LoginIP
	switch r.URL.Path {
	case "/register", "/verify":
		limit = settings.Limits.RegisterIP
	case wire.APIPrefix + "/auth/device-code":
		limit = settings.Limits.DeviceCodeIP
	case wire.APIPrefix + "/auth/device-code/poll":
		limit = settings.Limits.DeviceAPI
	}
	// Match an exhausted ingress bucket without exposing the stored expiry.
	return auth.Limited(max(1, (limit.Seconds+limit.Count-1)/limit.Count))
}

func (s *Services) publicIngress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.publicLimit(r); err != nil {
			s.reply(w, 0, nil, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Services) mountReports(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+"/reports", s.Guard.Device(http.HandlerFunc(s.report)))
}

func (s *Services) report(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var request wire.ReportRequest
	if httpx.DecodeJSON(auth.RequestBody(ctx), &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	reply, err := s.Abuse.SubmitReport(ctx, actor, request)
	s.reply(w, http.StatusOK, reply, err)
}
