package wire

const (
	OrganizationGrantIssuePath  = "/organizations/grants/issue"
	OrganizationGrantCheckPath  = "/organizations/grants/check"
	OrganizationGrantEndPath    = "/organizations/grants/end"
	OrganizationGrantRevokePath = "/organizations/grants/revoke"

	OrganizationHostCapability = "org-grant1"
	OrganizationDesktopAction  = "desktop"
	OrganizationGrantSeconds   = 120
)

type OrganizationGrantIssue struct {
	IdleLockCapability  string  `json:"idleLockCapability,omitempty"`
	DirectoryEpoch      *uint64 `json:"directoryEpoch,omitempty"`
	OrganizationID      string  `json:"organizationId"`
	MachineID           string  `json:"machineId"`
	Action              string  `json:"action"`
	ExpectedAudience    string  `json:"expectedAudience,omitempty"`
	DataRulesCapability string  `json:"dataRulesCapability,omitempty"`
}

type OrganizationGrant struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	Audience  string `json:"audience"`
	ExpiresAt int64  `json:"expiresAt"`
}

type OrganizationGrantCheck struct {
	IdleLockCapability  string `json:"idleLockCapability,omitempty"`
	IdleChallenge       string `json:"idleChallenge,omitempty"`
	PolicyCapability    string `json:"policyCapability,omitempty"`
	DataRulesCapability string `json:"dataRulesCapability,omitempty"`
	ID                  string `json:"id,omitempty"`
	Token               string `json:"token,omitempty"`
	SubjectAccount      string `json:"subjectAccount,omitempty"`
	SubjectDevice       string `json:"subjectDevice,omitempty"`
	Action              string `json:"action"`
}

type OrganizationGrantLease struct {
	IdleRecovery    *OrganizationIdleRecovery  `json:"idleRecovery,omitempty"`
	IdleVerified    bool                       `json:"idleVerified,omitempty"`
	Policy          *OrganizationSessionPolicy `json:"policy,omitempty"`
	ID              string                     `json:"id"`
	ExpiresAt       int64                      `json:"expiresAt"`
	RemainingMillis int64                      `json:"remainingMillis"`
}

type OrganizationIdleRecovery struct {
	OrganizationID string `json:"organizationId"`
	MachineID      string `json:"machineId"`
	ViewerDevice   string `json:"viewerDevice"`
	GrantID        string `json:"grantId"`
	Challenge      string `json:"challenge"`
}

type OrganizationGrantRevoke struct {
	OrganizationID string `json:"organizationId"`
	ID             string `json:"id"`
}

type OrganizationGrantEnd struct {
	ID string `json:"id"`
}
