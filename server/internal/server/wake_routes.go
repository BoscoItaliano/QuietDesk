package server

import (
	"crypto/ed25519"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/httpx"
)

func (s *Services) mountWake(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+wire.WakeOwnerPath, s.Guard.Device(http.HandlerFunc(s.wakeOwner)))
	mux.Handle("POST "+wire.APIPrefix+wire.WakeRuntimePath, s.publicIngress(http.HandlerFunc(s.wakeRuntime)))
}

func (s *Services) wakeOwner(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	var request wire.WakeOwnerRequest
	if httpx.DecodeJSON(auth.RequestBody(ctx), &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	if request.TestDevice != "" && !s.options.Features.WakeTestDevices {
		s.reply(w, 0, nil, auth.Reject(wire.CodeNotAllowed, "唤醒设备测试未启用"))
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	reply, err := s.Devices.WakeOwner(ctx, actor, request)
	s.reply(w, http.StatusOK, reply, err)
}

func (s *Services) wakeRuntime(w http.ResponseWriter, r *http.Request) {
	var request wire.WakeRuntimeRequest
	s.withMachine(w, r, &request, func(id string, key ed25519.PublicKey) (any, error) {
		if (request.TestDevice != "" || request.TestReceipt != nil) && !s.options.Features.WakeTestDevices {
			return nil, auth.Reject(wire.CodeNotAllowed, "唤醒设备测试未启用")
		}
		return s.Devices.WakeRuntime(r.Context(), id, key, request)
	})
}
