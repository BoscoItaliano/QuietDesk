package kernel

import (
	"context"
	"crypto/rand"
	"net/http"
	"sync"

	"quietdesk/account/wire"
)

// NewAssistInvitation generates the create request once so callers can retry it unchanged.
func NewAssistInvitation() (wire.AssistRequest, error) {
	code, err := wire.GenerateSecret(wire.SecretAssist)
	if err != nil {
		return wire.AssistRequest{}, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return wire.AssistRequest{}, err
	}
	return wire.AssistRequest{Action: wire.AssistCreate, Invite: "s_" + wire.EncodeB64U(id[:]), Code: code}, nil
}

func (k *Kernel) AssistDevice(ctx context.Context, req wire.AssistRequest) (reply wire.AssistStatusResponse, err error) {
	active, err := k.activeSession()
	if err != nil {
		return reply, err
	}
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.AssistDevicePath, req, &reply); err != nil {
		return wire.AssistStatusResponse{}, err
	}
	return reply, nil
}

// AssistGuest keeps the host credential in memory for the lifetime of one invitation.
type AssistGuest struct {
	client *apiClient
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	token  string
}

func (k *Kernel) NewAssistGuest() (*AssistGuest, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return nil, ErrInternal
	}
	if k.client == nil {
		return nil, ErrNoServer
	}
	token, err := wire.GenerateEnrollmentToken()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(k.work)
	return &AssistGuest{client: k.client, ctx: ctx, cancel: cancel, token: token}, nil
}

func (g *AssistGuest) Request(caller context.Context, req wire.AssistRequest) (reply wire.AssistStatusResponse, err error) {
	g.mu.Lock()
	req.GuestToken = g.token
	g.mu.Unlock()
	ctx, cancel := bindContext(g.ctx, caller)
	defer cancel()
	if _, err := g.client.request(ctx, http.MethodPost, wire.AssistGuestPath, req, nil, &reply); err != nil {
		return wire.AssistStatusResponse{}, err
	}
	return reply, nil
}

func (g *AssistGuest) Close() {
	g.cancel()
	g.mu.Lock()
	g.token = ""
	g.mu.Unlock()
}
