package wire

import (
	"crypto/ed25519"
	"net/netip"
)

const (
	ManagedMachineOwnerPath   = "/managed-machines/owner"
	ManagedMachineRuntimePath = "/managed-machines/runtime"
	MachineLeaseSeconds       = 90
)

type ManagedMachineAction string

const (
	MachineReserve       ManagedMachineAction = "reserve"
	MachineInspect       ManagedMachineAction = "inspect"
	MachineConfirm       ManagedMachineAction = "confirm"
	MachineUnlink        ManagedMachineAction = "unlink"
	MachineRevoke        ManagedMachineAction = "revoke"
	MachineWindowsSignIn ManagedMachineAction = "windowsSignIn"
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
	// An owner can explicitly request a fresh Windows sign-in address. This does
	// not imply that the user's desktop or any QuietDesk permission is available.
	WindowsSignIn bool `json:"windowsSignIn,omitempty"`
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
	if m.OnlineRole != MachineAgent || m.OnlineUntil-now > MachineLeaseSeconds {
		m.WindowsSignIn = false
	}
	return m
}

func (m ManagedMachinePresence) Valid() bool {
	return ValidDeviceUUID(m.ID) && m.Version > 0 && m.LastSeen >= 0 &&
		(!m.WindowsSignIn || m.OnlineRole == MachineAgent && m.OnlineUntil-m.LastSeen <= MachineLeaseSeconds) &&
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
}

func (r ManagedMachineOwnerRequest) PublicKey() (ed25519.PublicKey, error) {
	return decodeB64USize(r.SignPub, ed25519.PublicKeySize)
}

type ManagedMachineRuntimeRequest struct {
	Version       int64                `json:"version"`
	Role          ManagedMachineRole   `json:"role,omitempty"`
	WakeProof     string               `json:"wakeProof,omitempty"`
	HealthCapable bool                 `json:"healthCapable,omitempty"`
	Health        *ManagedHealthSample `json:"health,omitempty"`
	// Offered only after a server has acknowledged support. Omission on an
	// agent heartbeat withdraws the previous announcement.
	WindowsSignInAddress string `json:"windowsSignInAddress,omitempty"`
}

type ManagedMachineStatus struct {
	ManagedMachinePresence
	State                   ManagedMachineState `json:"state"`
	DeviceUUID              string              `json:"deviceUUID,omitempty"`
	ExpiresAt               int64               `json:"expiresAt,omitempty"`
	HealthGrant             *ManagedHealthGrant `json:"healthGrant,omitempty"`
	WakeChallenge           string              `json:"wakeChallenge,omitempty"`
	CanPublishWindowsSignIn bool                `json:"canPublishWindowsSignIn,omitempty"`
	WindowsSignInAddress    string              `json:"windowsSignInAddress,omitempty"`
}

// ValidWindowsSignInAddress accepts only a canonical, private IPv4 socket.
// Neither names nor arbitrary client arguments may come from the directory.
func ValidWindowsSignInAddress(address string) bool {
	if len(address) > 21 {
		return false
	}
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || endpoint.Port() == 0 || !endpoint.Addr().Is4() || endpoint.String() != address {
		return false
	}
	ip := endpoint.Addr()
	return ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}
