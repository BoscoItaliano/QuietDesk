package wire

const ManagedUpdatePath = "/managed-machines/update"

// ManagedUpdatePackage identifies one prepositioned Windows Managed Setup.
type ManagedUpdatePackage struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Signer  string `json:"signer"`
}

type ManagedUpdateRequest struct {
	Rollout string `json:"rollout"`
	Binding int64  `json:"binding"`
	Action  string `json:"action"`
	// Package binds a preflight, claim or result to the exact approved bytes.
	Package *ManagedUpdatePackage `json:"package,omitempty"`
}

type ManagedUpdateReply struct {
	Package       ManagedUpdatePackage `json:"package"`
	State         string               `json:"state"`
	StartsAt      int64                `json:"startsAt"`
	EndsAt        int64                `json:"endsAt"`
	Permit        bool                 `json:"permit,omitempty"`
	PermitSeconds int64                `json:"permitSeconds,omitempty"`
}
