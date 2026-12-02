package kernel

import (
	"context"
	"net/http"
	"slices"
	"time"

	"quietdesk/account/wire"
)

const organizationCheckTimeout = 1200 * time.Millisecond

type organizationHostGrant struct {
	id         string
	peer       wire.Certificate
	generation uint64
	deadline   time.Time
}

func (k *Kernel) ViewerStartOrganization(ctx context.Context, req wire.OrganizationGrantIssue) (ExchangeStart, error) {
	if !wire.ValidUUID(req.OrganizationID) || !wire.ValidUUID(req.MachineID) || req.Action != wire.OrganizationDesktopAction {
		return ExchangeStart{}, ErrInvalid
	}
	active, err := k.activeSession()
	if err != nil {
		return ExchangeStart{}, err
	}
	var grant wire.OrganizationGrant
	if err := k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationGrantIssuePath, req, &grant); err != nil {
		return ExchangeStart{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	now, err := k.localExchangeLocked()
	if err != nil || !k.sessionCurrentLocked(active) || ctx.Err() != nil {
		return ExchangeStart{}, ErrNotLogged
	}
	if !wire.ValidDeviceUUID(grant.Audience) || len(grant.Token) != 43 || grant.Audience == k.state.Identity.UUID ||
		grant.ExpiresAt <= now.Unix() || grant.ExpiresAt > now.Unix()+wire.OrganizationGrantSeconds {
		return ExchangeStart{}, ErrInternal
	}
	token := []byte(grant.Token)
	start, err := k.startViewerLocked(wire.ExchangeOrganization, grant.Audience, "", token)
	if err != nil {
		clear(token)
		return ExchangeStart{}, err
	}
	k.exchanges[start.Session].organizationExpiry = grant.ExpiresAt
	return start, nil
}

func (k *Kernel) organizationAllowedLocked(peer wire.Certificate) bool {
	settings := k.state.idSettings()
	return slices.Contains(k.metadata.Caps, wire.OrganizationHostCapability) && k.host.Sharing &&
		k.directAllowedLocked() && settings.Lists.allows(peer.AccountID, peer.NID)
}

func (k *Kernel) checkOrganizationGrant(ctx context.Context, active session, req wire.OrganizationGrantCheck) (wire.OrganizationGrantLease, error) {
	ctx, cancel := context.WithTimeout(ctx, organizationCheckTimeout)
	defer cancel()
	req.Action = wire.OrganizationDesktopAction
	var lease wire.OrganizationGrantLease
	err := k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationGrantCheckPath, req, &lease)
	if err == nil && (!wire.ValidUUID(lease.ID) || req.ID != "" && req.ID != lease.ID ||
		lease.RemainingMillis <= 0 || lease.RemainingMillis > wire.OrganizationGrantSeconds*1000) {
		err = ErrInternal
	}
	return lease, err
}

func (k *Kernel) hostOrganizationProofLocked(ctx context.Context, id string, s *exchangeSession, peer wire.Certificate, token string) (ExchangeStep, error) {
	if len(token) != 43 || !k.organizationAllowedLocked(peer) {
		return encryptedRejection(s, wire.ExchangeNotAllowed)
	}
	start := k.clock.Now()
	active := k.sessionLocked(k.work)
	k.mu.Unlock()
	lease, err := k.checkOrganizationGrant(ctx, active, wire.OrganizationGrantCheck{
		Token: token, SubjectAccount: peer.AccountID, SubjectDevice: peer.DeviceUUID,
	})
	k.mu.Lock()
	if k.exchanges[id] != s || !k.sessionCurrentLocked(active) || ctx.Err() != nil {
		return ExchangeStep{}, errHandshake
	}
	if _, localErr := k.localExchangeLocked(); err != nil || localErr != nil || !k.organizationAllowedLocked(peer) {
		return encryptedRejection(s, wire.ExchangeNotAllowed)
	}
	now := k.client.now()
	deadline := start.Add(time.Duration(lease.RemainingMillis) * time.Millisecond)
	exp := min(lease.ExpiresAt, s.localExpiry, peer.ExpiresAt)
	deadline = minTime(deadline, k.clock.Now().Add(time.Unix(exp, 0).Sub(now)))
	ms := deadline.Sub(k.clock.Now()).Milliseconds()
	if ms <= 0 || !k.clock.Now().Before(s.until) {
		return encryptedRejection(s, wire.ExchangeNotAllowed)
	}
	s.phase, s.peer, s.decisionExpiry = hostWaitDecision, peer, exp
	s.organizationGrant = organizationHostGrant{lease.ID, peer, k.generation, deadline}
	return ExchangeStep{Decision: &ExchangeDecision{
		Mode: "organization", Action: "confirm", Scope: wire.ScopeDesktop, ExpiresAt: exp, ExpiresInMS: ms,
		Peer: ExchangePeer{ExchangeTarget: targetFromCert(peer), AccountID: peer.AccountID, SameAccount: peer.AccountID == k.state.Account.ID},
	}}, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (k *Kernel) registerOrganizationGrantLocked(id string, grant organizationHostGrant) error {
	for credential, existing := range k.organizationGrants {
		if !k.liveOrganizationGrantLocked(existing) {
			delete(k.organizationGrants, credential)
		}
	}
	if len(k.organizationGrants) >= maxExchanges || k.organizationGrants[id].id != "" {
		return ErrInvalid
	}
	if k.organizationGrants == nil {
		k.organizationGrants = make(map[string]organizationHostGrant)
	}
	k.organizationGrants[id] = grant
	return nil
}

func (k *Kernel) liveOrganizationGrantLocked(grant organizationHostGrant) bool {
	return k.phase == LoggedIn && !k.closed && !k.loggingOut && k.maintenanceAllowed() && grant.generation == k.generation &&
		k.clock.Now().Before(grant.deadline) && k.organizationAllowedLocked(grant.peer)
}

// OrganizationCredentialActive polls an already claimed grant. A transient
// transport failure preserves only the remainder of the original local lease.
func (k *Kernel) OrganizationCredentialActive(ctx context.Context, credential string) bool {
	k.mu.Lock()
	grant := k.organizationGrants[credential]
	if !k.liveOrganizationGrantLocked(grant) {
		delete(k.organizationGrants, credential)
		k.mu.Unlock()
		return false
	}
	active := k.sessionLocked(k.work)
	k.mu.Unlock()
	_, err := k.checkOrganizationGrant(ctx, active, wire.OrganizationGrantCheck{ID: grant.id})
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.organizationGrants[credential].id != grant.id {
		return false
	}
	if !k.liveOrganizationGrantLocked(grant) ||
		err != nil && PublicError(err).Code != ErrNetwork.Code {
		delete(k.organizationGrants, credential)
		return false
	}
	return true
}
