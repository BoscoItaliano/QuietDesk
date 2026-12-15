package kernel

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"

	"quietdesk/account/wire"
)

// MachineIdentity is provisioned to the host's protected storage by the platform.
type MachineIdentity identity

func NewMachineIdentity() (MachineIdentity, error) {
	id, err := newIdentity(rand.Reader)
	return MachineIdentity(id), err
}

func (m MachineIdentity) Reservation(deviceUUID string) (wire.ManagedMachineOwnerRequest, error) {
	if !m.valid() || !wire.ValidDeviceUUID(deviceUUID) {
		return wire.ManagedMachineOwnerRequest{}, ErrInvalid
	}
	key := identity(m).privateKey()
	defer clear(key)
	return wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: m.UUID, DeviceUUID: deviceUUID,
		SignPub: wire.EncodeB64U(key.Public().(ed25519.PublicKey))}, nil
}

func (m MachineIdentity) valid() bool {
	return wire.ValidDeviceUUID(m.UUID) && len(m.Seed) == ed25519.SeedSize
}

func (k *Kernel) ManageMachine(ctx context.Context, req wire.ManagedMachineOwnerRequest) (wire.ManagedMachineStatus, error) {
	check := req.Action == wire.MachineCheckBoot || req.Action == wire.MachineReadBootCheck
	k.mu.Lock()
	active, err := k.activeSessionLocked()
	supported := k.state.Info.Features.WindowsBootCheck
	k.mu.Unlock()
	if err != nil {
		return wire.ManagedMachineStatus{}, err
	}
	if check {
		if !supported || !wire.ValidDeviceUUID(req.ID) || req.Version <= 0 || !wire.ValidDeviceUUID(req.CheckID) ||
			!wire.ValidDeviceUUID(req.DeviceUUID) || req.DeviceUUID == active.identity.UUID || req.SignPub != "" {
			return wire.ManagedMachineStatus{}, ErrInvalid
		}
	} else if req.CheckID != "" {
		return wire.ManagedMachineStatus{}, ErrInvalid
	}
	var reply wire.ManagedMachineStatus
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.ManagedMachineOwnerPath, req, &reply); err != nil {
		return wire.ManagedMachineStatus{}, err
	}
	if !reply.Valid() || !reply.State.Valid() || reply.ID != req.ID || reply.DeviceUUID != "" && !wire.ValidDeviceUUID(reply.DeviceUUID) {
		return wire.ManagedMachineStatus{}, ErrInternal
	}
	if reply.BootChallenge != "" || check != (reply.BootCheck != nil) {
		return wire.ManagedMachineStatus{}, ErrInternal
	}
	if result := reply.BootCheck; result != nil {
		now := active.client.now().Unix()
		if result.ID != req.CheckID || reply.DeviceUUID != req.DeviceUUID || reply.Version != req.Version ||
			reply.State != wire.MachineBound || reply.OnlineRole != wire.MachineAgent ||
			result.ExpiresAt <= now || result.ExpiresAt > now+50 || reply.OnlineUntil <= now ||
			result.RespondedAt < 0 || result.RespondedAt >= result.ExpiresAt ||
			result.RespondedAt > reply.LastSeen || result.RespondedAt != 0 && result.ExpiresAt-result.RespondedAt > 45 {
			return wire.ManagedMachineStatus{}, ErrInternal
		}
	}
	return reply, nil
}

// ReportMachine uses the configured server and the caller's machine credential. A
// dedicated kernel can report before a desktop user signs in.
func (k *Kernel) ReportMachine(caller context.Context, credential MachineIdentity, req wire.ManagedMachineRuntimeRequest) (wire.ManagedMachineStatus, error) {
	var reply wire.ManagedMachineStatus
	ctx, cancel, client, err := k.machineContext(caller, credential)
	if err != nil {
		return reply, err
	}
	defer cancel()
	id := identity(credential)
	report := func() error {
		reply = wire.ManagedMachineStatus{}
		if _, err := client.request(ctx, http.MethodPost, wire.ManagedMachineRuntimePath, req, &id, &reply); err != nil {
			return err
		}
		if !reply.Valid() || !reply.State.Valid() || reply.ID != credential.UUID || reply.Version != req.Version || reply.DeviceUUID != "" {
			return ErrInternal
		}
		if reply.BootCheck != nil || reply.BootChallenge != "" && (req.Role != wire.MachineAgent ||
			reply.State != wire.MachineBound || !wire.ValidServerID(reply.BootChallenge)) {
			return ErrInternal
		}
		return nil
	}
	if err := report(); err != nil {
		return reply, err
	}
	if req.Role.Live() && reply.WakeChallenge != "" {
		if !wire.ValidDeviceUUID(reply.WakeChallenge) {
			return reply, ErrInternal
		}
		req.WakeProof = reply.WakeChallenge
		if err := report(); err != nil {
			return reply, err
		}
	}
	return reply, nil
}

func (k *Kernel) machineContext(caller context.Context, credential MachineIdentity) (context.Context, func(), *apiClient, error) {
	if !credential.valid() {
		return nil, nil, nil, ErrInvalid
	}
	k.mu.Lock()
	client, work, closed := k.client, k.work, k.closed
	k.mu.Unlock()
	if closed {
		return nil, nil, nil, ErrInternal
	}
	if client == nil {
		return nil, nil, nil, ErrNoServer
	}
	ctx, cancel := bindContext(work, caller)
	return ctx, cancel, client, nil
}

func machinePresenceAt(p *wire.ManagedMachinePresence, now int64) *wire.ManagedMachinePresence {
	if p == nil {
		return nil
	}
	value := p.At(now)
	return &value
}

func (k *Kernel) EnrollMachine(caller context.Context, credential MachineIdentity, req wire.MachineEnrollmentRequest) (wire.MachineEnrollmentReceipt, error) {
	var reply wire.MachineEnrollmentReceipt
	ctx, cancel, client, err := k.machineContext(caller, credential)
	if err != nil {
		return reply, err
	}
	defer cancel()
	id := identity(credential)
	if _, err := client.request(ctx, http.MethodPost, wire.ManagedMachineEnrollmentPath, req, &id, &reply); err != nil {
		return reply, err
	}
	if reply.MachineID != id.UUID || reply.MachineVersion != req.MachineVersion ||
		reply.InviteID != req.InviteID || reply.OrganizationID != req.OrganizationID || reply.GroupID != req.GroupID ||
		reply.EnrolledAt <= 0 {
		return reply, ErrInternal
	}
	return reply, nil
}

func (k *Kernel) MachineUpdate(caller context.Context, credential MachineIdentity, req wire.ManagedUpdateRequest) (wire.ManagedUpdateReply, error) {
	var reply wire.ManagedUpdateReply
	ctx, cancel, client, err := k.machineContext(caller, credential)
	if err != nil {
		return reply, err
	}
	defer cancel()
	id := identity(credential)
	_, err = client.request(ctx, http.MethodPost, wire.ManagedUpdatePath, req, &id, &reply)
	return reply, err
}

func (k *Kernel) AuthorizeManagedBackup(caller context.Context, credential MachineIdentity, req wire.ManagedBackupRequest) (wire.ManagedBackupGrant, error) {
	var grant wire.ManagedBackupGrant
	ctx, cancel, client, err := k.machineContext(caller, credential)
	if err != nil {
		return grant, err
	}
	defer cancel()
	id := identity(credential)
	if _, err = client.request(ctx, http.MethodPost, wire.ManagedBackupPath, req, &id, &grant); err != nil {
		return grant, err
	}
	if !wire.ValidUUID(grant.Organization) || grant.Now <= 0 || grant.ExpiresAt <= grant.Now {
		return grant, ErrInternal
	}
	return grant, nil
}
