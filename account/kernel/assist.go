package kernel

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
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
	client       *apiClient
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	token        string
	organization string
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
	return newAssistGuest(k.work, k.client)
}

// OpenPortableAssistGuest opens a single invitation without initializing account storage or device identity.
func OpenPortableAssistGuest(ctx context.Context, origin string, allowLoopback bool) (*AssistGuest, error) {
	return openPortableAssistGuest(ctx, origin, "", "", allowLoopback)
}

// OpenScopedPortableAssistGuest requires a server that enforces organization-scoped assistance.
func OpenScopedPortableAssistGuest(ctx context.Context, origin, serverID, organization string, allowLoopback bool) (*AssistGuest, error) {
	if !wire.ValidUUID(organization) || !wire.ValidServerID(serverID) {
		return nil, ErrInvalid
	}
	return openPortableAssistGuest(ctx, origin, serverID, organization, allowLoopback)
}

func openPortableAssistGuest(ctx context.Context, origin, serverID, organization string, allowLoopback bool) (*AssistGuest, error) {
	origin = strings.TrimSpace(origin)
	if !wire.ValidServerURL(origin, allowLoopback) {
		return nil, ErrInvalid
	}
	client := newAPIClient(origin, "", nil, realClock{}, rand.Reader, 0)
	info, err := client.info(ctx, allowLoopback)
	if err != nil {
		return nil, err
	}
	if !info.Features.TemporaryAssist {
		return nil, Error{Code: "not_available", Message: "此账号服务器未开启临时协助"}
	}
	if organization != "" {
		if info.ServerID != serverID {
			return nil, Error{Code: "assist_server_mismatch", Message: "账号服务器身份与协助包绑定的服务器不匹配"}
		}
		if !info.Features.ScopedAssist {
			return nil, Error{Code: "assist_scope_unavailable", Message: "此账号服务器不支持组织限定的临时协助"}
		}
	}
	guest, err := newAssistGuest(context.Background(), client)
	if err == nil {
		guest.organization = organization
	}
	return guest, err
}

func newAssistGuest(parent context.Context, client *apiClient) (*AssistGuest, error) {
	token, err := wire.GenerateEnrollmentToken()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	return &AssistGuest{client: client, ctx: ctx, cancel: cancel, token: token}, nil
}

func (g *AssistGuest) Request(caller context.Context, req wire.AssistRequest) (reply wire.AssistStatusResponse, err error) {
	g.mu.Lock()
	req.GuestToken = g.token
	req.OrganizationID = g.organization
	g.mu.Unlock()
	ctx, cancel := bindContext(g.ctx, caller)
	defer cancel()
	if _, err := g.client.request(ctx, http.MethodPost, wire.AssistGuestPath, req, nil, &reply); err != nil {
		return wire.AssistStatusResponse{}, err
	}
	if g.organization != "" && reply.OrganizationID != g.organization {
		return wire.AssistStatusResponse{}, Error{Code: "assist_scope_unavailable", Message: "账号服务器未确认此协助包绑定的组织，协助已停止"}
	}
	return reply, nil
}

func (g *AssistGuest) Close() {
	g.cancel()
	g.mu.Lock()
	g.token = ""
	g.mu.Unlock()
}

// AssistRetryAfter returns the service's throttling interval for portable frontends.
func AssistRetryAfter(err error) int {
	var service *serviceError
	if errors.As(err, &service) {
		return service.reply.Error.RetryAfter
	}
	return 0
}
