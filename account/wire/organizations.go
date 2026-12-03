package wire

const (
	OrganizationListPath  = "/organizations/list"
	OrganizationRoutePath = "/organizations/route"
	OrganizationWritePath = "/organizations/write"
)

type OrganizationRole string

const (
	OrganizationOwner      OrganizationRole = "owner"
	OrganizationAdmin      OrganizationRole = "admin"
	OrganizationMember     OrganizationRole = "member"
	OrganizationTechnician OrganizationRole = "technician"
)

func (r OrganizationRole) Manages() bool {
	return r == OrganizationOwner || r == OrganizationAdmin
}

type Organization struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	OwnerID  string           `json:"ownerId"`
	Role     OrganizationRole `json:"role"`
	Revision int64            `json:"revision"`
}

type OrganizationListRequest struct {
	DirectoryEpoch *uint64 `json:"directoryEpoch,omitempty"`
	OrganizationID string  `json:"organizationId,omitempty"`
	View           string  `json:"view"`
	After          string  `json:"after,omitempty"`
}

type OrganizationDeviceReference struct {
	DirectoryEpoch *uint64 `json:"directoryEpoch,omitempty"`
	OrganizationID string  `json:"organizationId"`
	MachineID      string  `json:"machineId"`
}

type OrganizationRoute struct {
	Device   DeviceSummary `json:"device"`
	Platform string        `json:"platform"`
	Port     uint16        `json:"port"`
	LAN      []string      `json:"lan"`
}

type OrganizationListEntry struct {
	OwnerName     string `json:"ownerName,omitempty"`
	DesktopAccess string `json:"desktopAccess,omitempty"`

	ID        string           `json:"id"`
	Name      string           `json:"name,omitempty"`
	Role      OrganizationRole `json:"role,omitempty"`
	Active    bool             `json:"active,omitempty"`
	GroupID   string           `json:"groupId,omitempty"`
	GroupName string           `json:"groupName,omitempty"`
	Custodian string           `json:"custodianId,omitempty"`
	Remaining int64            `json:"remaining,omitempty"`
	ExpiresAt int64            `json:"expiresAt,omitempty"`
	Status    string           `json:"status,omitempty"`
}

type OrganizationPage struct {
	Organization *Organization           `json:"organization,omitempty"`
	Entries      []OrganizationListEntry `json:"entries"`
	Next         string                  `json:"next,omitempty"`
}

type OrganizationWriteRequest struct {
	MutationID      string           `json:"mutationId"`
	OrganizationID  string           `json:"organizationId,omitempty"`
	Action          string           `json:"action"`
	TargetID        string           `json:"targetId,omitempty"`
	GroupID         string           `json:"groupId,omitempty"`
	Name            string           `json:"name,omitempty"`
	Role            OrganizationRole `json:"role,omitempty"`
	MaxUses         int64            `json:"maxUses,omitempty"`
	LifetimeMinutes int64            `json:"lifetimeMinutes,omitempty"`
	InviteCode      string           `json:"inviteCode,omitempty"`
}

type OrganizationWriteReply struct {
	ID string `json:"id"`
}
