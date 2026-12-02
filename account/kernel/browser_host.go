package kernel

import (
	"context"
	"net/http"

	"quietdesk/account/wire"
)

func (k *Kernel) BrowserHost(ctx context.Context, server, device string, request wire.BrowserHostRequest) (wire.BrowserHostReply, error) {
	var reply wire.BrowserHostReply
	active, err := k.activeSession()
	if err != nil {
		return reply, err
	}
	if active.client.origin != server || active.identity.UUID != device {
		return reply, ErrInvalid
	}
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.BrowserHostPath, request, &reply)
	return reply, err
}
