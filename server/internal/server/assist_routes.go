package server

import (
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/httpx"
)

func (s *Services) mountAssist(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+wire.AssistDevicePath, s.Guard.Device(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, _ := auth.DeviceActor(r.Context())
		s.assist(w, r, actor, false, auth.RequestBody(r.Context()))
	})))
	mux.Handle("POST "+wire.APIPrefix+wire.AssistGuestPath, s.publicIngress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := httpx.ReadBody(r)
		if err != nil {
			s.reply(w, 0, nil, badRequest())
			return
		}
		s.assist(w, r, auth.Actor{IP: s.Guard.IP(r)}, true, body)
	})))
}

func (s *Services) assist(w http.ResponseWriter, r *http.Request, actor auth.Actor, guest bool, body []byte) {
	w.Header().Set("Cache-Control", "no-store")
	var request wire.AssistRequest
	if httpx.DecodeJSON(body, &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	reply, err := s.Sessions.Assist(r.Context(), actor, guest, request)
	s.reply(w, http.StatusOK, reply, err)
}
