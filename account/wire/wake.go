package wire

import (
	"bytes"
	"net"
)

const (
	WakeOwnerPath   = "/wake/owner"
	WakeRuntimePath = "/wake/runtime"
)

type WakeOwnerAction string

const (
	WakeConfigureSite WakeOwnerAction = "site"
	WakeRegister      WakeOwnerAction = "register"
	WakeUnregister    WakeOwnerAction = "unregister"
	WakeList          WakeOwnerAction = "list"
	WakeCreate        WakeOwnerAction = "create"
	WakeInspect       WakeOwnerAction = "inspect"
	WakeCancel        WakeOwnerAction = "cancel"
)

type WakeOwnerRequest struct {
	Action     WakeOwnerAction `json:"action"`
	Machine    string          `json:"machine,omitempty"`
	Site       string          `json:"site,omitempty"`
	Proxy      string          `json:"proxy,omitempty"`
	MAC        string          `json:"mac,omitempty"`
	Key        string          `json:"key,omitempty"`
	ID         string          `json:"id,omitempty"`
	TestDevice string          `json:"testDevice,omitempty"` // On create, explicitly confirms the enrolled test device.
}

type WakeMember struct {
	Machine    string `json:"machine"`
	Site       string `json:"site"`
	Proxy      string `json:"proxy,omitempty"`
	MAC        string `json:"mac,omitempty"`
	TestDevice string `json:"testDevice,omitempty"`
}

type WakeOwnerReply struct {
	Members []WakeMember `json:"members,omitempty"`
	Job     *WakeJob     `json:"job,omitempty"`
	Reason  WakeReason   `json:"reason,omitempty"`
}

type WakeState string

const (
	WakePending  WakeState = "pending"
	WakeClaimed  WakeState = "claimed"
	WakeSent     WakeState = "sent"
	WakeOnline   WakeState = "online"
	WakeTimedOut WakeState = "timed_out"
	WakeFailed   WakeState = "failed"
	WakeRevoked  WakeState = "revoked"
)

type WakeReason string

const (
	WakeNotRegistered        WakeReason = "not_registered"
	WakeNoProxy              WakeReason = "no_proxy"
	WakeSiteMismatch         WakeReason = "site_mismatch"
	WakeNoInterface          WakeReason = "no_interface"
	WakeSendFailed           WakeReason = "send_failed"
	WakeDispatchUnknown      WakeReason = "dispatch_unknown"
	WakeExpired              WakeReason = "expired"
	WakeAuthorizationRevoked WakeReason = "authorization_revoked"
	WakeCanceled             WakeReason = "canceled"
	WakeTestConfirmation     WakeReason = "test_device_confirmation_required"
	WakeTestRejected         WakeReason = "test_device_provider_rejected"
)

func (r WakeReason) LocalResult() bool {
	return r == "" || r == WakeNoInterface || r == WakeSendFailed
}

type WakeJob struct {
	ID            string           `json:"id"`
	RequestedBy   string           `json:"requestedBy"`
	Target        string           `json:"target"`
	TargetVersion int64            `json:"targetVersion"`
	Proxy         string           `json:"proxy"`
	ProxyVersion  int64            `json:"proxyVersion"`
	Site          string           `json:"site"`
	CreatedAt     int64            `json:"createdAt"`
	ExpiresAt     int64            `json:"expiresAt"`
	State         WakeState        `json:"state"`
	Reason        WakeReason       `json:"reason,omitempty"`
	ClaimedAt     int64            `json:"claimedAt,omitempty"`
	SentAt        int64            `json:"sentAt,omitempty"`
	OnlineAt      int64            `json:"onlineAt,omitempty"`
	TestDevice    string           `json:"testDevice,omitempty"`
	TestReceipt   *WakeTestReceipt `json:"testReceipt,omitempty"`
}

type WakeRuntimeRequest struct {
	Version     int64            `json:"version"`
	Site        string           `json:"site"`
	ID          string           `json:"id,omitempty"` // Empty claims work; otherwise reports one result.
	Reason      WakeReason       `json:"reason,omitempty"`
	TestDevice  string           `json:"testDevice,omitempty"`
	TestReceipt *WakeTestReceipt `json:"testReceipt,omitempty"`
}

// WakeTestReceipt contains independent observations reported by the authorized
// test relay. Target presence is established separately by the target heartbeat.
type WakeTestReceipt struct {
	Provider  WakeTestProviderResult `json:"provider"`
	Forwarded bool                   `json:"forwarded"`
	Power     WakeTestPower          `json:"power"`
}

type WakeTestProviderResult string

const (
	WakeTestProviderUnknown   WakeTestProviderResult = "unknown"
	WakeTestProviderConfirmed WakeTestProviderResult = "confirmed"
	WakeTestProviderRejected  WakeTestProviderResult = "rejected"
)

type WakeTestPower string

const (
	WakeTestPowerUnknown WakeTestPower = "unknown"
	WakeTestPowerOn      WakeTestPower = "on"
	WakeTestPowerOff     WakeTestPower = "off"
)

func (r WakeTestReceipt) Valid() bool {
	return (r.Provider == WakeTestProviderUnknown || r.Provider == WakeTestProviderConfirmed || r.Provider == WakeTestProviderRejected) &&
		(r.Power == WakeTestPowerUnknown || r.Power == WakeTestPowerOn || r.Power == WakeTestPowerOff)
}

type WakeRuntimeReply struct {
	Job *WakeJob `json:"job,omitempty"`
	// MAC and budget occur only in the one response granting dispatch.
	MAC          string `json:"mac,omitempty"`
	BudgetMillis int64  `json:"budgetMillis,omitempty"`
}

const WakeGrantMillis int64 = 5000

func ParseWakeMAC(text string) (net.HardwareAddr, error) {
	if len(text) > 17 {
		return nil, ErrFormat
	}
	mac, err := net.ParseMAC(text)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || bytes.Equal(mac, make([]byte, 6)) {
		return nil, ErrFormat
	}
	return mac, nil
}
