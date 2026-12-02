package server

import (
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/httpx"
)

func (s *Services) mountManagedMachines(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedMachineOwnerPath, s.Guard.Device(http.HandlerFunc(s.manageMachine)))
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedMachineRuntimePath, s.publicIngress(http.HandlerFunc(s.reportMachine)))
}

func (s *Services) manageMachine(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	var request wire.ManagedMachineOwnerRequest
	if httpx.DecodeJSON(auth.RequestBody(ctx), &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	actor, _ := auth.DeviceActor(ctx)
	reply, err := s.Devices.ManageMachine(ctx, actor, request)
	s.reply(w, http.StatusOK, reply, err)
}

func (s *Services) reportMachine(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	headers, err := wire.ReadRequestHeaders(r.Header)
	if err != nil || !wire.ValidDeviceUUID(headers.Device) {
		s.reply(w, 0, nil, auth.Reject(wire.CodeBadSignature, "请求签名无效"))
		return
	}
	body, err := httpx.ReadBody(r)
	var request wire.ManagedMachineRuntimeRequest
	if err != nil || httpx.DecodeJSON(body, &request) != nil {
		s.reply(w, 0, nil, badRequest())
		return
	}
	key, err := s.Devices.MachineKey(ctx, headers.Device)
	if err == nil {
		err = s.Guard.VerifyMachine(r, body, headers, key)
	}
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	reply, err := s.Devices.ReportMachine(ctx, headers.Device, key, request)
	s.reply(w, http.StatusOK, reply, err)
}
