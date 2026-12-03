package wire

const (
	AssistDevicePath = "/assist/device"
	AssistGuestPath  = "/assist/guest"
)

type AssistAction string

const (
	AssistCreate    AssistAction = "create"
	AssistClaim     AssistAction = "claim"
	AssistStatus    AssistAction = "status"
	AssistDecide    AssistAction = "decide"
	AssistHandoff   AssistAction = "handoff"
	AssistConnected AssistAction = "connected"
	AssistClose     AssistAction = "close"
)

type AssistState string

const (
	AssistWaiting      AssistState = "waiting"
	AssistConfirmation AssistState = "confirmation"
	AssistApproved     AssistState = "approved"
	AssistActive       AssistState = "connected"
	AssistDenied       AssistState = "denied"
	AssistRevoked      AssistState = "revoked"
	AssistExpired      AssistState = "expired"
	AssistEnded        AssistState = "ended"
)

func (s AssistState) Live() bool {
	switch s {
	case AssistWaiting, AssistConfirmation, AssistApproved, AssistActive:
		return true
	}
	return false
}

type AssistDecision string

const (
	AssistDeny        AssistDecision = "deny"
	AssistView        AssistDecision = "view"
	AssistViewControl AssistDecision = "view_control"
)

type AssistRequest struct {
	Action         AssistAction   `json:"action"`
	Invite         string         `json:"invite,omitempty"`
	Code           string         `json:"code,omitempty"`
	Decision       AssistDecision `json:"decision,omitempty"`
	OrganizationID string         `json:"organizationId,omitempty"`
	GuestToken     string         `json:"guestToken,omitempty"`
}

type AssistStatusResponse struct {
	Invite         string         `json:"invite"`
	State          AssistState    `json:"state"`
	Reason         string         `json:"reason,omitempty"`
	ExpiresAt      int64          `json:"expiresAt"`
	PollAfter      int            `json:"pollAfter,omitempty"`
	Lease          int            `json:"lease,omitempty"`
	OrganizationID string         `json:"organizationId,omitempty"`
	Provider       string         `json:"provider,omitempty"`
	Technician     string         `json:"technician,omitempty"`
	Permission     AssistDecision `json:"permission,omitempty"`
	Handoff        *AssistRoute   `json:"handoff,omitempty"`
}

type AssistRoute struct {
	Session  string              `json:"session"`
	Relay    RelayTicketResponse `json:"relay"`
	Password string              `json:"password"`
}
