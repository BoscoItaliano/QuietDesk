package server

import (
	"net/http"

	"quietdesk/account/wire"
	protocol "quietdesk/relay"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/relay"
)

func (s *Services) relayUsage(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		s.reply(w, 0, nil, badRequest())
		return
	}
	identity, err := protocol.ReadUsageAuth(r.Header)
	if err != nil {
		s.reply(w, 0, nil, relay.ErrUsageSignature)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, protocol.UsageMaxBody)
	body, err := httpx.ReadBody(r)
	if err != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	s.reply(w, http.StatusOK, wire.OKResponse{OK: true}, s.Relay.AcceptUsage(r.Context(), identity, body))
}
