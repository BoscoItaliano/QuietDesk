package kernel

import (
	"context"
	"crypto/rand"
	"net/http"
	"slices"

	"quietdesk/account/wire"
)

func (k *Kernel) RegisterOrganizationDevice(ctx context.Context, organization string, epoch uint64) (wire.OrganizationWriteReply, error) {
	var reply wire.OrganizationWriteReply
	if !wire.ValidUUID(organization) || !(slices.Contains(k.metadata.Caps, wire.OrganizationViewOnlyCapability) ||
		slices.Contains(k.metadata.Caps, wire.ManagedHostAccessCapability)) {
		return reply, ErrInvalid
	}
	active, err := k.activeTeamSession(&epoch)
	if err != nil {
		return reply, err
	}
	// Verify membership before provisioning a machine binding.
	var page wire.OrganizationPage
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationListPath,
		wire.OrganizationListRequest{OrganizationID: organization, View: "team-devices"}, &page); err != nil {
		return reply, err
	}
	if page.Organization == nil || page.Organization.Role == wire.OrganizationTechnician {
		return reply, Error{Code: string(wire.CodeDenied), Message: "仅组织成员可以将本机加入团队"}
	}
	var directory wire.DirectoryResponse
	if err := k.deviceRequest(ctx, active, http.MethodGet, "/devices", nil, &directory); err != nil {
		return reply, err
	}
	var machineID string
	for _, device := range directory.Devices {
		if device.UUID == active.identity.UUID && device.ManagedMachine != nil {
			machineID = device.ManagedMachine.ID
			break
		}
	}
	if machineID == "" {
		machineID, err = k.bindOrganizationDevice(ctx, active)
		if err != nil {
			return reply, err
		}
	}
	mutation, err := newIdentity(rand.Reader)
	if err != nil {
		return reply, err
	}
	clear(mutation.Seed)
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationWritePath,
		wire.OrganizationWriteRequest{OrganizationID: organization, MutationID: mutation.UUID, Action: "assign-machine", TargetID: machineID}, &reply)
	return reply, err
}

func (k *Kernel) bindOrganizationDevice(ctx context.Context, active session) (string, error) {
	// This credential proves a separate machine identity once. Ordinary desktop
	// sessions use the enrolled application device, and have no machine agent.
	machine, err := NewMachineIdentity()
	if err != nil {
		return "", err
	}
	defer clear(machine.Seed)
	reserve, err := machine.Reservation(active.identity.UUID)
	if err != nil {
		return "", err
	}
	var pending wire.ManagedMachineStatus
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.ManagedMachineOwnerPath, reserve, &pending); err != nil {
		return "", err
	}
	ctx, cancel := bindContext(active.ctx, ctx)
	defer cancel()
	credential := identity(machine)
	var proved wire.ManagedMachineStatus
	if _, err := active.client.request(ctx, http.MethodPost, wire.ManagedMachineRuntimePath,
		wire.ManagedMachineRuntimeRequest{Version: pending.Version}, &credential, &proved); err != nil {
		return "", err
	}
	var bound wire.ManagedMachineStatus
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.ManagedMachineOwnerPath,
		wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: machine.UUID, Version: pending.Version}, &bound); err != nil {
		return "", err
	}
	if bound.ID != machine.UUID || bound.State != wire.MachineBound || bound.DeviceUUID != active.identity.UUID {
		return "", ErrInternal
	}
	return bound.ID, nil
}
