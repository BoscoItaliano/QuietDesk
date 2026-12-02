package server

import (
	"io"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/browserhost"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/ratelimit"
)

func (s *Services) mountBrowserHost(mux *http.ServeMux) {
	service := browserhost.Service{DB: s.db, Clock: s.ring.Clock}
	mux.Handle("POST "+wire.APIPrefix+wire.BrowserHostPath, s.Guard.Device(deviceJSONHandler(s, service.Host)))
	mux.Handle("POST "+wire.BrowserSignalPrefix, s.publicIngress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Vary", "Origin")
		key := ratelimit.Key{Scope: "browser-signal-ip", Value: s.Guard.IP(r)}
		if delay := s.Limiter.Allow(key, config.Bucket{Count: 240, Seconds: 60}); delay > 0 {
			s.reply(w, 0, nil, auth.Limited(delay))
			return
		}
		var req browserhost.BrowserRequest
		// A credential-free text/plain request avoids a preflight exposing the route.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, wire.MaxAPIBodyBytes))
		if err != nil || httpx.DecodeJSON(body, &req) != nil {
			s.reply(w, 0, nil, badRequest())
			return
		}
		origin := r.Header.Get("Origin")
		allowed, answer, err := service.Exchange(r.Context(), origin, req)
		if allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		if answer != nil || err != nil {
			s.reply(w, http.StatusOK, answer, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})))
}
