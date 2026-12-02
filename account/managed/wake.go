package managed

import (
	"context"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
)

func (r *Runtime) configureWake(command Command) error {
	if r.state == nil || r.state.Retired || r.state.Version <= 0 || r.WakeBinding == nil {
		return kernel.ErrInvalid
	}
	state := *r.state
	state.Command = command.ID
	state.Wake = nil
	if command.Action == "wake-enable" {
		if !wire.ValidDeviceUUID(command.Site) {
			return kernel.ErrInvalid
		}
		binding, err := r.WakeBinding(command.Interface)
		if err != nil {
			return err
		}
		state.Wake = &windowsWake{command.Site, command.Interface, binding}
	}
	if err := r.save(&state); err != nil {
		return err
	}
	r.state = &state
	return nil
}

func (r *Runtime) runWake(ctx context.Context) {
	var site, issue string
	if r.state != nil && r.state.Wake != nil && !r.state.Retired && r.WakeBinding != nil {
		site = r.state.Wake.Site
		if r.status.Machine == nil || r.status.Machine.State != wire.MachineBound || r.status.Machine.OnlineUntil <= time.Now().Unix() {
			issue = "等待受管机器的有效在线心跳"
		} else if err := r.pollWake(ctx, *r.state.Wake); err != nil {
			issue = kernel.PublicError(err).Message
		}
	}
	if site != r.status.WakeSite || issue != r.status.WakeIssue {
		r.status.WakeSite, r.status.WakeIssue = site, issue
		r.publishStatus = true
	}
}

func (r *Runtime) pollWake(ctx context.Context, wake windowsWake) error {
	binding, err := r.WakeBinding(wake.Interface)
	if err != nil {
		return err
	}
	if binding != wake.Binding {
		return kernel.Error{Code: "no_interface", Message: "站点接口已变化，请重新绑定"}
	}
	b, err := r.channel()
	if err != nil {
		return err
	}
	request, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var result wire.WakeRuntimeReply
	return call(request, b, "wake.relay", map[string]any{"credential": r.state.Credential, "version": r.state.Version,
		"site": wake.Site, "interface": wake.Binding}, &result)
}
