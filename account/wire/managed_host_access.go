package wire

const (
	ManagedHostAccessPath       = "/organizations/host-access"
	ManagedHostAccessCapability = "managed-host-access1"
)

type ManagedHostAccess struct {
	OrganizationID string `json:"organizationId,omitempty"`
	Revision       int64  `json:"revision,omitempty"`
	Required       bool   `json:"required"`
	Detached       bool   `json:"detached,omitempty"`
}
