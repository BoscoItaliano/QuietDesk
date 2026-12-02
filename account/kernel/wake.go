package kernel

import (
	"context"
	"net"
	"net/http"
	"time"

	"quietdesk/account/wire"
)

func (k *Kernel) WakeOwner(ctx context.Context, req wire.WakeOwnerRequest) (wire.WakeOwnerReply, error) {
	var reply wire.WakeOwnerReply
	active, err := k.activeSession()
	if err != nil {
		return reply, err
	}
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.WakeOwnerPath, req, &reply)
	return reply, err
}

// WakeMachine is the signed wire entry point for platform-owned relay implementations.
func (k *Kernel) WakeMachine(ctx context.Context, credential MachineIdentity, req wire.WakeRuntimeRequest) (wire.WakeRuntimeReply, error) {
	ctx, cancel, client, err := k.machineContext(ctx, credential)
	if err != nil {
		return wire.WakeRuntimeReply{}, err
	}
	defer cancel()
	return requestWake(ctx, client, identity(credential), req)
}

// RelayWake handles at most one job using the site's locally provisioned interface name.
func (k *Kernel) RelayWake(ctx context.Context, credential MachineIdentity, version int64, site, interfaceName string) (wire.WakeRuntimeReply, error) {
	if !nativeWakeSupported {
		return wire.WakeRuntimeReply{}, ErrInvalid
	}
	return k.relayWake(ctx, credential, version, site, interfaceName, nativeWake)
}

type wakeTransport func(context.Context, string, []byte) wire.WakeReason

func (k *Kernel) relayWake(ctx context.Context, credential MachineIdentity, version int64, site, interfaceName string, send wakeTransport) (wire.WakeRuntimeReply, error) {
	ctx, done, client, err := k.machineContext(ctx, credential)
	if err != nil {
		return wire.WakeRuntimeReply{}, err
	}
	defer done()
	id := identity(credential)
	req := wire.WakeRuntimeRequest{Version: version, Site: site}
	start := time.Now()
	claim, err := requestWake(ctx, client, id, req)
	if err != nil || claim.Job == nil || claim.Job.State != wire.WakeClaimed {
		return claim, err
	}
	job := claim.Job
	mac, err := wire.ParseWakeMAC(claim.MAC)
	if err != nil || !wire.ValidDeviceUUID(job.ID) || !wire.ValidDeviceUUID(job.Target) ||
		job.Proxy != credential.UUID || job.ProxyVersion != version || job.Site != site ||
		claim.BudgetMillis <= 0 || claim.BudgetMillis > wire.WakeGrantMillis {
		return wire.WakeRuntimeReply{}, ErrInternal
	}
	// Charge the entire request round trip against the dispatch window.
	dispatch, cancel := context.WithDeadline(ctx, start.Add(time.Duration(claim.BudgetMillis)*time.Millisecond))
	defer cancel()
	if dispatch.Err() != nil {
		return wire.WakeRuntimeReply{Job: job}, dispatch.Err()
	}
	req.ID = job.ID
	req.Reason = send(dispatch, interfaceName, wakePacket(mac))
	receiptContext, cancelReceipt := context.WithTimeout(ctx, 3*time.Second)
	receipt, err := requestWake(receiptContext, client, id, req)
	retry := err != nil && ctx.Err() == nil && PublicError(err).Code == ErrNetwork.Code
	cancelReceipt()
	if retry {
		return requestWake(ctx, client, id, req)
	}
	return receipt, err
}

func requestWake(ctx context.Context, client *apiClient, id identity, req wire.WakeRuntimeRequest) (wire.WakeRuntimeReply, error) {
	var reply wire.WakeRuntimeReply
	_, err := client.request(ctx, http.MethodPost, wire.WakeRuntimePath, req, &id, &reply)
	return reply, err
}

func wakePacket(mac net.HardwareAddr) []byte {
	var packet [102]byte
	for i := range 6 {
		packet[i] = 0xff
	}
	for i := 6; i < len(packet); i += 6 {
		copy(packet[i:], mac)
	}
	return packet[:]
}
