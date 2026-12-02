package wire

const ManagedMachineEnrollmentPath = "/managed-machines/enroll"

type MachineEnrollmentRequest struct {
	InviteID       string `json:"inviteId"`
	OrganizationID string `json:"organizationId"`
	GroupID        string `json:"groupId"`
	MachineID      string `json:"machineId"`
	MachineVersion int64  `json:"machineVersion"`
	InstallVersion string `json:"installVersion"`
	Code           string `json:"code"`
}

type MachineEnrollmentReceipt struct {
	InviteID       string                    `json:"inviteId"`
	OrganizationID string                    `json:"organizationId"`
	GroupID        string                    `json:"groupId"`
	MachineID      string                    `json:"machineId"`
	MachineVersion int64                     `json:"machineVersion"`
	InstallVersion string                    `json:"installVersion"`
	EnrolledAt     int64                     `json:"enrolledAt"`
	Policy         OrganizationSessionPolicy `json:"policy"`
}
