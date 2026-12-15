package managed

import (
	"context"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
)

// Only the admin-writable control directory can request a binding. A delayed
// request must never be applied to a replacement installation or network.
func (r *Runtime) configureSignIn(ctx context.Context, command Command) error {
	if r.state == nil || r.state.Retired || r.state.Version <= 0 ||
		r.state.Proposal.ID != command.Machine || r.WindowsSignInProbe == nil {
		return kernel.ErrInvalid
	}
	state := *r.state
	state.Command = command.ID
	state.SignInBinding = ""
	if command.Action == "windows-sign-in-enable" {
		m := r.status.Machine
		now := time.Now().Unix()
		if command.Version != state.Version || command.ExpiresAt <= now || command.ExpiresAt > now+120 ||
			m == nil || m.State != wire.MachineBound || m.ID != command.Machine || m.Version != state.Version ||
			!m.CanPublishWindowsSignIn || m.OnlineRole != wire.MachineAgent || m.OnlineUntil <= now || r.status.ReportError != nil {
			return kernel.Error{Code: "unavailable", Message: "请确认受管机器已绑定、支持 Windows 登录且心跳有效，再重试"}
		}
		if r.WindowsSignInProbe().Address(command.Interface) == "" {
			return kernel.Error{Code: "unavailable", Message: "所选网络或 Windows 登录入口已变更，请重新检查"}
		}
		state.SignInBinding = command.Interface
	}
	if err := r.save(&state); err != nil {
		return err
	}
	r.state = &state
	r.refreshSignIn()
	// Immediately request publication or withdrawal. Retain the previous
	// acknowledgement on network failure until its server-side lease expires.
	r.nextReport = time.Time{}
	if m := r.status.Machine; m != nil && m.State == wire.MachineBound {
		r.report(ctx, wire.MachineAgent)
		r.nextReport = time.Now().Add(25 * time.Second)
	}
	return nil
}

func (r *Runtime) refreshSignIn() {
	var state, addr string
	enabled := r.state != nil && !r.state.Retired && r.state.SignInBinding != ""
	if enabled {
		state = "unknown"
		if r.WindowsSignInProbe != nil {
			probe := r.WindowsSignInProbe()
			state = probe.State
			addr = probe.Address(r.state.SignInBinding)
			if state == "ready" && addr == "" {
				state = "networkChanged"
			}
		}
	}
	if r.signInAddress != addr {
		r.signInAddress = addr
		r.nextReport = time.Time{}
	}
	if r.status.WindowsSignInEnabled != enabled || r.status.WindowsSignInState != state {
		r.status.WindowsSignInEnabled = enabled
		r.status.WindowsSignInState = state
		r.publishStatus = true
	}
}
