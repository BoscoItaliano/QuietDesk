package server

import (
	"crypto/ed25519"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/httpx"
)

func (s *Services) mountManagedMachines(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedMachineOwnerPath, s.Guard.Device(http.HandlerFunc(s.manageMachine)))
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedMachineEnrollmentPath, s.publicIngress(http.HandlerFunc(s.enrollMachine)))
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedUpdatePath, s.publicIngress(http.HandlerFunc(s.machineUpdate)))
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedMachineRuntimePath, s.publicIngress(http.HandlerFunc(s.reportMachine)))
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedBackupPath, s.publicIngress(http.HandlerFunc(s.machineBackup)))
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
	var request wire.ManagedMachineRuntimeRequest
	s.withMachine(w, r, &request, func(id string, key ed25519.PublicKey) (any, error) {
		return s.Devices.ReportMachine(r.Context(), id, key, request)
	})
}

func (s *Services) withMachine(w http.ResponseWriter, r *http.Request, request any, handle func(string, ed25519.PublicKey) (any, error)) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	headers, err := wire.ReadRequestHeaders(r.Header)
	if err != nil || !wire.ValidDeviceUUID(headers.Device) {
		s.reply(w, 0, nil, auth.Reject(wire.CodeBadSignature, "请求签名无效"))
		return
	}
	body, err := httpx.ReadBody(r)
	if err != nil || httpx.DecodeJSON(body, request) != nil {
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
	reply, err := handle(headers.Device, key)
	s.reply(w, http.StatusOK, reply, err)
}

func (s *Services) enrollMachine(w http.ResponseWriter, r *http.Request) {
	var request wire.MachineEnrollmentRequest
	s.withMachine(w, r, &request, func(id string, key ed25519.PublicKey) (any, error) {
		return s.Organizations.EnrollMachine(r.Context(), id, key, request)
	})
}

func (s *Services) machineUpdate(w http.ResponseWriter, r *http.Request) {
	var request wire.ManagedUpdateRequest
	s.withMachine(w, r, &request, func(id string, key ed25519.PublicKey) (any, error) {
		return s.Organizations.MachineUpdate(r.Context(), id, key, request)
	})
}

func (s *Services) machineBackup(w http.ResponseWriter, r *http.Request) {
	var req wire.ManagedBackupRequest
	s.withMachine(w, r, &req, func(id string, key ed25519.PublicKey) (any, error) {
		if s.options.BackupPolicyFile == "" {
			return nil, auth.Reject(wire.CodeNotAllowed, "受管备份尚未启用")
		}
		policies, err := devices.LoadBackupPolicies(s.options.BackupPolicyFile)
		if err != nil {
			return nil, auth.Reject(wire.CodeUnavailable, "受管备份授权配置暂不可用")
		}
		return s.Devices.ManagedBackup(r.Context(), id, key, req, policies)
	})
}
