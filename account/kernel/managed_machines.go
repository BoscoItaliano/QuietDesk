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
	active, err := k.activeSession()
	if err != nil {
		return wire.ManagedMachineStatus{}, err
	}
	var reply wire.ManagedMachineStatus
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.ManagedMachineOwnerPath, req, &reply); err != nil {
		return wire.ManagedMachineStatus{}, err
	}
	if !reply.Valid() || !reply.State.Valid() || reply.ID != req.ID || reply.DeviceUUID != "" && !wire.ValidDeviceUUID(reply.DeviceUUID) {
		return wire.ManagedMachineStatus{}, ErrInternal
	}
	return reply, nil
}

// ReportMachine uses the configured server and the caller's machine credential. A
// dedicated kernel can report before a desktop user signs in.
func (k *Kernel) ReportMachine(caller context.Context, credential MachineIdentity, req wire.ManagedMachineRuntimeRequest) (wire.ManagedMachineStatus, error) {
	if !credential.valid() {
		return wire.ManagedMachineStatus{}, ErrInvalid
	}
	k.mu.Lock()
	client, work, closed := k.client, k.work, k.closed
	k.mu.Unlock()
	if closed {
		return wire.ManagedMachineStatus{}, ErrInternal
	}
	if client == nil {
		return wire.ManagedMachineStatus{}, ErrNoServer
	}
	ctx, cancel := bindContext(work, caller)
	defer cancel()
	id := identity(credential)
	var reply wire.ManagedMachineStatus
	if _, err := client.request(ctx, http.MethodPost, wire.ManagedMachineRuntimePath, req, &id, &reply); err != nil {
		return wire.ManagedMachineStatus{}, err
	}
	if !reply.Valid() || !reply.State.Valid() || reply.ID != id.UUID || reply.Version != req.Version || reply.DeviceUUID != "" {
		return wire.ManagedMachineStatus{}, ErrInternal
	}
	return reply, nil
}

func machinePresenceAt(p *wire.ManagedMachinePresence, now int64) *wire.ManagedMachinePresence {
	if p == nil {
		return nil
	}
	value := p.At(now)
	return &value
}
