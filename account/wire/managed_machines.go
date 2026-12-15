package wire

import "crypto/ed25519"

const (
	ManagedMachineOwnerPath   = "/managed-machines/owner"
	ManagedMachineRuntimePath = "/managed-machines/runtime"
)

type ManagedMachineAction string

const (
	MachineReserve       ManagedMachineAction = "reserve"
	MachineInspect       ManagedMachineAction = "inspect"
	MachineConfirm       ManagedMachineAction = "confirm"
	MachineUnlink        ManagedMachineAction = "unlink"
	MachineRevoke        ManagedMachineAction = "revoke"
	MachineCheckBoot     ManagedMachineAction = "checkBoot"
	MachineReadBootCheck ManagedMachineAction = "readBootCheck"
)

type ManagedMachineState string

const (
	MachinePending  ManagedMachineState = "pending"
	MachineProved   ManagedMachineState = "proved"
	MachineBound    ManagedMachineState = "bound"
	MachineDetached ManagedMachineState = "detached"
	MachineRevoked  ManagedMachineState = "revoked"
)

func (s ManagedMachineState) Valid() bool {
	switch s {
	case MachinePending, MachineProved, MachineBound, MachineDetached, MachineRevoked:
		return true
	default:
		return false
	}
}

type ManagedMachineRole string

const (
	MachineAgent   ManagedMachineRole = "agent"
	MachineHost    ManagedMachineRole = "host"
	MachineOffline ManagedMachineRole = "offline"
)

func (r ManagedMachineRole) Live() bool { return r == MachineAgent || r == MachineHost }

const (
	DeviceReferencePersonal = "personal"
	DeviceReferenceMachine  = "machine"
)

type DeviceReference struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (d DirectoryDevice) Reference() DeviceReference {
	return DeviceReference{Kind: DeviceReferencePersonal, ID: d.UUID}
}

type ManagedMachinePresence struct {
	ID          string             `json:"id"`
	Version     int64              `json:"version"`
	OnlineRole  ManagedMachineRole `json:"onlineRole,omitempty"`
	LastRole    ManagedMachineRole `json:"lastRole,omitempty"`
	LastSeen    int64              `json:"lastSeen,omitempty"`
	OnlineUntil int64              `json:"onlineUntil,omitempty"`
}

func (m ManagedMachinePresence) Reference() DeviceReference {
	return DeviceReference{Kind: DeviceReferenceMachine, ID: m.ID}
}

func (m ManagedMachinePresence) At(now int64) ManagedMachinePresence {
	if m.OnlineUntil > now {
		m.OnlineRole = m.LastRole
	} else {
		m.OnlineRole, m.OnlineUntil = "", 0
	}
	return m
}

func (m ManagedMachinePresence) Valid() bool {
	return ValidDeviceUUID(m.ID) && m.Version > 0 && m.LastSeen >= 0 &&
		(m.LastRole == "" || m.LastRole.Live()) &&
		(m.OnlineRole == "" && m.OnlineUntil == 0 ||
			m.OnlineRole.Live() && m.OnlineRole == m.LastRole && m.OnlineUntil > m.LastSeen)
}

type ManagedMachineOwnerRequest struct {
	Action     ManagedMachineAction `json:"action"`
	ID         string               `json:"id"`
	Version    int64                `json:"version,omitempty"`
	DeviceUUID string               `json:"deviceUUID,omitempty"`
	SignPub    string               `json:"signPub,omitempty"`
	CheckID    string               `json:"checkID,omitempty"`
}

func (r ManagedMachineOwnerRequest) PublicKey() (ed25519.PublicKey, error) {
	return decodeB64USize(r.SignPub, ed25519.PublicKeySize)
}

type ManagedMachineRuntimeRequest struct {
	BootProof     string               `json:"bootProof,omitempty"`
	Version       int64                `json:"version"`
	Role          ManagedMachineRole   `json:"role,omitempty"`
	WakeProof     string               `json:"wakeProof,omitempty"`
	HealthCapable bool                 `json:"healthCapable,omitempty"`
	Health        *ManagedHealthSample `json:"health,omitempty"`
}

type ManagedMachineStatus struct {
	ManagedMachinePresence
	BootChallenge string              `json:"bootChallenge,omitempty"`
	BootCheck     *WindowsBootCheck   `json:"bootCheck,omitempty"`
	State         ManagedMachineState `json:"state"`
	DeviceUUID    string              `json:"deviceUUID,omitempty"`
	ExpiresAt     int64               `json:"expiresAt,omitempty"`
	HealthGrant   *ManagedHealthGrant `json:"healthGrant,omitempty"`
	WakeChallenge string              `json:"wakeChallenge,omitempty"`
}

// This receipt proves a response by the bound machine agent. It does not
// authorize a desktop, convey a user identity or imply video/input readiness.
type WindowsBootCheck struct {
	ID          string `json:"id"`
	ExpiresAt   int64  `json:"expiresAt"`
	RespondedAt int64  `json:"respondedAt,omitempty"`
}
