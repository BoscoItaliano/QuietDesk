package wire

const (
	OrganizationPolicyReadPath     = "/organizations/policy/read"
	OrganizationPolicyWritePath    = "/organizations/policy/write"
	OrganizationPolicyCapability   = "org-policy1"
	OrganizationViewOnlyCapability = "org-view-only1"
)

// OrganizationPermissionProfile contains additive restrictions. False inherits
// whatever limits the other scopes and the host already enforce.
type OrganizationPermissionProfile struct {
	DenyControl      bool `json:"denyControl"`
	RequireWatermark bool `json:"requireWatermark"`
}

type OrganizationPolicySource struct {
	Scope    string `json:"scope"`
	TargetID string `json:"targetId"`
	Version  int64  `json:"version"`
	OrganizationPermissionProfile
}

type OrganizationSessionPolicy struct {
	OrganizationPermissionProfile
	DataRules *OrganizationDataRules     `json:"dataRules,omitempty"`
	Sources   []OrganizationPolicySource `json:"sources"`
}

type OrganizationPolicyRead struct {
	OrganizationID string `json:"organizationId"`
	MachineID      string `json:"machineId"`
}

type OrganizationPolicyView struct {
	Revision  int64                     `json:"revision"`
	Effective OrganizationSessionPolicy `json:"effective"`
}

type OrganizationPolicyWrite struct {
	OrganizationID string                         `json:"organizationId"`
	Scope          string                         `json:"scope"`
	TargetID       string                         `json:"targetId"`
	IfRevision     int64                          `json:"ifRevision"`
	Profile        *OrganizationPermissionProfile `json:"profile,omitempty"`
	RestoreVersion int64                          `json:"restoreVersion,omitempty"`
}

type OrganizationPolicyWritten struct {
	Revision int64 `json:"revision"`
}

func (p OrganizationPermissionProfile) SupportedBy(full, viewOnly bool) bool {
	return full || !p.RequireWatermark && viewOnly
}

const OrganizationDataRulesCapability = "org-data-rules1"
const OrganizationIdleLockCapability = "org-idle-lock1"

// OrganizationDataRules applies to the host side of an organization desktop session.
type OrganizationDataRules struct {
	IdleLockSeconds   int  `json:"idleLockSeconds,omitempty"`
	VerifyViewer      bool `json:"verifyViewer,omitempty"`
	FilesToHost       bool `json:"denyFilesToHost,omitempty"`
	FilesToViewer     bool `json:"denyFilesToViewer,omitempty"`
	ClipboardToHost   bool `json:"denyClipboardToHost,omitempty"`
	ClipboardToViewer bool `json:"denyClipboardToViewer,omitempty"`
	Recording         bool `json:"denyRecording,omitempty"`
}
