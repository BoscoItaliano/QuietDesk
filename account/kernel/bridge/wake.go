package bridge

import (
	"context"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
)

func dispatchMachine(ctx context.Context, k *kernel.Kernel, request Request) (any, error) {
	switch request.Op {
	case "machine.new":
		if err := read(request.Params, &struct{}{}); err != nil {
			return nil, err
		}
		return kernel.NewMachineIdentity()
	case "machine.reservation":
		params := struct {
			Credential kernel.MachineIdentity `json:"credential"`
			DeviceUUID string                 `json:"deviceUUID"`
		}{}
		if err := read(request.Params, &params); err != nil {
			return nil, err
		}
		defer clear(params.Credential.Seed)
		return params.Credential.Reservation(params.DeviceUUID)
	case "machine.enroll":
		params := struct {
			Credential kernel.MachineIdentity        `json:"credential"`
			Request    wire.MachineEnrollmentRequest `json:"request"`
		}{}
		if err := read(request.Params, &params); err != nil {
			return nil, err
		}
		defer clear(params.Credential.Seed)
		return k.EnrollMachine(ctx, params.Credential, params.Request)
	case "machine.update":
		params := struct {
			Credential kernel.MachineIdentity    `json:"credential"`
			Request    wire.ManagedUpdateRequest `json:"request"`
		}{}
		if err := read(request.Params, &params); err != nil {
			return nil, err
		}
		defer clear(params.Credential.Seed)
		return k.MachineUpdate(ctx, params.Credential, params.Request)
	case "machine.report":
		params := struct {
			Credential kernel.MachineIdentity            `json:"credential"`
			Request    wire.ManagedMachineRuntimeRequest `json:"request"`
		}{}
		if err := read(request.Params, &params); err != nil {
			return nil, err
		}
		defer clear(params.Credential.Seed)
		return k.ReportMachine(ctx, params.Credential, params.Request)
	case "wake.owner":
		var params wire.WakeOwnerRequest
		if err := read(request.Params, &params); err != nil {
			return nil, err
		}
		return k.WakeOwner(ctx, params)
	case "wake.relay":
		params := struct {
			Credential kernel.MachineIdentity `json:"credential"`
			Version    int64                  `json:"version"`
			Site       string                 `json:"site"`
			Interface  string                 `json:"interface"`
		}{}
		if err := read(request.Params, &params); err != nil {
			return nil, err
		}
		defer clear(params.Credential.Seed)
		return k.RelayWake(ctx, params.Credential, params.Version, params.Site, params.Interface)
	case "wake.runtime":
		params := struct {
			Credential kernel.MachineIdentity  `json:"credential"`
			Request    wire.WakeRuntimeRequest `json:"request"`
		}{}
		if err := read(request.Params, &params); err != nil {
			return nil, err
		}
		defer clear(params.Credential.Seed)
		return k.WakeMachine(ctx, params.Credential, params.Request)
	default:
		return nil, kernel.ErrInvalid
	}
}
