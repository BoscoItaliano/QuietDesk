package bridge

import (
	"context"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
)

type ownerWakeAttempt struct {
	key string
	job *wire.WakeJob
}

type directoryWakeReply struct {
	wire.WakeOwnerReply
	Status string `json:"status,omitempty"`
}

func (b *Bridge) deviceWake(ctx context.Context, k *kernel.Kernel, request Request) (any, error) {
	var params struct {
		wire.WakeOwnerRequest
		Epoch *uint64 `json:"epoch"`
	}
	if err := read(request.Params, &params); err != nil {
		return nil, err
	}
	b.wakeMu.Lock()
	defer b.wakeMu.Unlock()

	session, _, epoch, err := k.DirectorySession()
	if err != nil {
		b.wakeSession, b.wakeAttempts = nil, nil
		return nil, err
	}
	if params.Epoch == nil || *params.Epoch != epoch {
		return nil, kernel.ErrNotLogged
	}
	if b.wakeSession != session {
		b.wakeSession, b.wakeAttempts = session, make(map[string]ownerWakeAttempt)
	}
	snapshot := k.Snapshot()
	if !snapshot.Server.Features.WakeRelay {
		return nil, kernel.Error{Code: "wake_unsupported", Message: "当前账号服务器未启用站点唤醒"}
	}
	if snapshot.DirectoryEpoch != epoch || session.Err() != nil {
		return nil, kernel.ErrNotLogged
	}
	if params.Action != "list" {
		known := false
		for _, peer := range snapshot.Devices {
			if peer.ManagedMachine != nil && peer.ManagedMachine.ID == params.Machine {
				known = true
				break
			}
		}
		if !known {
			return nil, kernel.Error{Code: "wake_target_missing", Message: "设备没有有效的受管机器绑定"}
		}
	}
	return b.updateWake(ctx, session, k.WakeOwner, params.WakeOwnerRequest)
}

func (b *Bridge) updateWake(ctx, session context.Context, owner func(context.Context, wire.WakeOwnerRequest) (wire.WakeOwnerReply, error), request wire.WakeOwnerRequest) (directoryWakeReply, error) {
	ctx, cancel := directoryContext(session, ctx)
	defer cancel()
	if ctx.Err() != nil {
		return directoryWakeReply{}, kernel.ErrNotLogged
	}
	machine := request.Machine
	attempt := b.wakeAttempts[machine]
	switch request.Action {
	case wire.WakeCreate:
		if attempt.job != nil && wakeOutstanding(attempt.job.State) {
			request = wire.WakeOwnerRequest{Action: wire.WakeInspect, ID: attempt.job.ID}
		} else {
			if attempt.key == "" || attempt.job != nil {
				attempt = ownerWakeAttempt{key: directoryUUID()}
				b.wakeAttempts[machine] = attempt
			}
			request = wire.WakeOwnerRequest{Action: wire.WakeCreate, Machine: machine, Key: attempt.key}
		}
	case wire.WakeInspect, wire.WakeCancel:
		if attempt.job == nil {
			return directoryWakeReply{}, nil
		}
		request = wire.WakeOwnerRequest{Action: request.Action, ID: attempt.job.ID}
	case wire.WakeList, wire.WakeConfigureSite, wire.WakeRegister, wire.WakeUnregister:
		return wakeSettingsReply(ctx, owner, request)
	default:
		return directoryWakeReply{}, kernel.ErrInvalid
	}
	response, err := owner(ctx, request)
	if err != nil {
		return directoryWakeReply{}, err
	}
	if response.Reason != "" && response.Job == nil {
		delete(b.wakeAttempts, machine)
		return directoryWakeReply{WakeOwnerReply: response, Status: wakeReason(response.Reason)}, nil
	}
	job := response.Job
	if job == nil || job.Target != machine || (request.ID != "" && job.ID != request.ID) {
		return directoryWakeReply{}, kernel.ErrInvalid
	}
	attempt.job = job
	b.wakeAttempts[machine] = attempt
	return directoryWakeReply{WakeOwnerReply: response, Status: wakeStatus(job)}, nil
}

func wakeSettingsReply(ctx context.Context, owner func(context.Context, wire.WakeOwnerRequest) (wire.WakeOwnerReply, error), request wire.WakeOwnerRequest) (directoryWakeReply, error) {
	response, err := owner(ctx, request)
	return directoryWakeReply{WakeOwnerReply: response, Status: wakeReason(response.Reason)}, err
}

func wakeOutstanding(state wire.WakeState) bool {
	return state == wire.WakePending || state == wire.WakeClaimed || state == wire.WakeSent
}

func wakeStatus(job *wire.WakeJob) string {
	var status string
	switch job.State {
	case wire.WakePending:
		return "已受理，等待站点代理领取"
	case wire.WakeClaimed:
		return "站点代理已领取，等待代发回执"
	case wire.WakeSent:
		return "站点代理已代发，等待目标上线"
	case wire.WakeOnline:
		return "已收到目标上线确认"
	case wire.WakeTimedOut:
		status = "等待超时"
		if job.SentAt > 0 {
			status = "站点代理已代发，等待目标上线超时"
		}
	case wire.WakeFailed:
		status = "唤醒失败"
	case wire.WakeRevoked:
		if job.Reason == wire.WakeCanceled {
			return "已取消等待"
		}
		status = "授权已撤销"
	default:
		return "服务器返回未知唤醒状态"
	}
	if reason := wakeReason(job.Reason); reason != "" {
		status += " · " + reason
	}
	return status
}

func wakeReason(reason wire.WakeReason) string {
	switch reason {
	case wire.WakeNotRegistered:
		return "请先设置站点并登记目标网卡"
	case wire.WakeNoProxy:
		return "请为目标选择同站点已配置的代理"
	case wire.WakeSiteMismatch:
		return "目标与代理必须属于同一站点"
	case wire.WakeNoInterface:
		return "代理没有可用的已绑定接口"
	case wire.WakeSendFailed:
		return "代理未能发送唤醒包"
	case wire.WakeDispatchUnknown:
		return "未收到代理代发回执"
	case wire.WakeAuthorizationRevoked:
		return "站点或代理授权已撤销"
	case "", wire.WakeExpired, wire.WakeCanceled:
		return ""
	default:
		return "服务器返回未知原因"
	}
}
