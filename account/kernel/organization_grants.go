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
	policy     *wire.OrganizationSessionPolicy
	peer       wire.Certificate
	generation uint64
	deadline   time.Time
}

func (k *Kernel) ViewerStartOrganization(ctx context.Context, req wire.OrganizationGrantIssue) (ExchangeStart, error) {
	if !wire.ValidUUID(req.OrganizationID) || !wire.ValidUUID(req.MachineID) || req.Action != wire.OrganizationDesktopAction {
		return ExchangeStart{}, ErrInvalid
	}
	active, err := k.activeTeamSession(req.DirectoryEpoch)
	if err != nil {
		return ExchangeStart{}, err
	}
	req.DirectoryEpoch = nil
	req.IdleLockCapability = ""
	if active.organizationIdleLock && slices.Contains(k.metadata.Caps, wire.OrganizationIdleLockCapability) {
		req.IdleLockCapability = wire.OrganizationIdleLockCapability
	}
	req.DataRulesCapability = ""
	if slices.Contains(k.metadata.Caps, wire.OrganizationDataRulesCapability) {
		req.DataRulesCapability = wire.OrganizationDataRulesCapability
	}
	var grant wire.OrganizationGrant
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationGrantIssuePath, req, &grant)
	if req.IdleLockCapability != "" && serviceCode(err) == wire.CodeBadRequest {
		// An older server may reject the new field after a rolling downgrade.
		req.IdleLockCapability = ""
		err = k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationGrantIssuePath, req, &grant)
	}
	if err != nil {
		return ExchangeStart{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	now, err := k.localExchangeLocked()
	if err != nil || !k.sessionCurrentLocked(active) || ctx.Err() != nil {
		return ExchangeStart{}, ErrNotLogged
	}
	if !wire.ValidDeviceUUID(grant.Audience) || len(grant.Token) != 43 || grant.Audience == k.state.Identity.UUID || req.ExpectedAudience != "" && req.ExpectedAudience != grant.Audience ||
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
	if active.organizationIdleLock && slices.Contains(k.metadata.Caps, wire.OrganizationIdleLockCapability) {
		req.IdleLockCapability = wire.OrganizationIdleLockCapability
	}
	if slices.Contains(k.metadata.Caps, wire.OrganizationPolicyCapability) {
		req.PolicyCapability = wire.OrganizationPolicyCapability
		if slices.Contains(k.metadata.Caps, wire.OrganizationDataRulesCapability) {
			req.DataRulesCapability = wire.OrganizationDataRulesCapability
		}
	} else if slices.Contains(k.metadata.Caps, wire.OrganizationViewOnlyCapability) {
		req.PolicyCapability = wire.OrganizationViewOnlyCapability
	}
	var lease wire.OrganizationGrantLease
	err := k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationGrantCheckPath, req, &lease)
	if req.IdleLockCapability != "" && req.IdleChallenge == "" && serviceCode(err) == wire.CodeBadRequest {
		req.IdleLockCapability = ""
		err = k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationGrantCheckPath, req, &lease)
	}
	if err == nil && (!wire.ValidUUID(lease.ID) || req.ID != "" && req.ID != lease.ID ||
		req.PolicyCapability == wire.OrganizationViewOnlyCapability && lease.Policy == nil ||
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
	if serviceCode(err) == wire.CodeOrganizationPolicyUnsupported {
		return encryptedRejection(s, wire.ExchangeUnsupported)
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
	s.organizationGrant = organizationHostGrant{id: lease.ID, policy: lease.Policy, peer: peer, generation: k.generation, deadline: deadline}
	return ExchangeStep{Decision: &ExchangeDecision{
		OrganizationGrantID: lease.ID, Mode: "organization", Policy: lease.Policy, Action: "confirm", Scope: wire.ScopeDesktop, ExpiresAt: exp, ExpiresInMS: ms,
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

func sameOrganizationPolicy(a, b *wire.OrganizationSessionPolicy) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	sameRules := a.DataRules == nil && b.DataRules == nil ||
		a.DataRules != nil && b.DataRules != nil && *a.DataRules == *b.DataRules
	return sameRules && a.OrganizationPermissionProfile == b.OrganizationPermissionProfile && slices.Equal(a.Sources, b.Sources)
}

type OrganizationCredentialStatus struct {
	OK           bool                           `json:"ok"`
	State        string                         `json:"state"`
	IdleRecovery *wire.OrganizationIdleRecovery `json:"idleRecovery,omitempty"`
	IdleVerified bool                           `json:"idleVerified,omitempty"`
}

func (k *Kernel) OrganizationCredentialActive(ctx context.Context, credential string) bool {
	return k.OrganizationCredentialStatus(ctx, credential).OK
}

// OrganizationCredentialStatus rechecks the effective sources bound during
// onsite approval. Offline use only consumes the original monotonic lease.
func (k *Kernel) OrganizationCredentialStatus(ctx context.Context, credential string) OrganizationCredentialStatus {
	return k.OrganizationCredentialIdleStatus(ctx, credential, "")
}

func (k *Kernel) OrganizationCredentialIdleStatus(ctx context.Context, credential, challenge string) OrganizationCredentialStatus {
	k.mu.Lock()
	grant := k.organizationGrants[credential]
	if !k.liveOrganizationGrantLocked(grant) {
		delete(k.organizationGrants, credential)
		k.mu.Unlock()
		return k.inactiveOrganizationStatus(grant)
	}
	active := k.sessionLocked(k.work)
	k.mu.Unlock()
	lease, err := k.checkOrganizationGrant(ctx, active, wire.OrganizationGrantCheck{ID: grant.id, IdleChallenge: challenge})
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.organizationGrants[credential].id != grant.id {
		return OrganizationCredentialStatus{State: "revoked"}
	}
	if !k.liveOrganizationGrantLocked(grant) {
		delete(k.organizationGrants, credential)
		return k.inactiveOrganizationStatus(grant)
	}
	if err == nil && sameOrganizationPolicy(grant.policy, lease.Policy) {
		return OrganizationCredentialStatus{OK: true, State: "online", IdleRecovery: lease.IdleRecovery, IdleVerified: lease.IdleVerified}
	}
	if err != nil && PublicError(err).Code == ErrNetwork.Code && (grant.policy == nil || grant.policy.DataRules == nil) {
		return OrganizationCredentialStatus{OK: true, State: "offline"}
	}
	delete(k.organizationGrants, credential)
	if err == nil || serviceCode(err) == wire.CodeOrganizationPolicyUnsupported {
		return OrganizationCredentialStatus{State: "policy_changed"}
	}
	return OrganizationCredentialStatus{State: "revoked"}
}

func (k *Kernel) inactiveOrganizationStatus(grant organizationHostGrant) OrganizationCredentialStatus {
	if grant.id != "" && !k.clock.Now().Before(grant.deadline) {
		return OrganizationCredentialStatus{State: "expired"}
	}
	return OrganizationCredentialStatus{State: "revoked"}
}

func (k *Kernel) ReadOrganizationPolicy(ctx context.Context, req wire.OrganizationPolicyRead) (wire.OrganizationPolicyView, error) {
	var reply wire.OrganizationPolicyView
	active, err := k.activeSession()
	if err != nil {
		return reply, err
	}
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationPolicyReadPath, req, &reply)
	return reply, err
}

func (k *Kernel) WriteOrganizationPolicy(ctx context.Context, req wire.OrganizationPolicyWrite) (wire.OrganizationPolicyWritten, error) {
	var reply wire.OrganizationPolicyWritten
	active, err := k.activeSession()
	if err != nil {
		return reply, err
	}
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationPolicyWritePath, req, &reply)
	return reply, err
}

func (k *Kernel) ReportOrganizationEnd(ctx context.Context, req wire.OrganizationGrantEnd) error {
	if !wire.ValidUUID(req.ID) {
		return ErrInvalid
	}
	active, err := k.activeSession()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, organizationCheckTimeout)
	defer cancel()
	return k.deviceRequest(ctx, active, http.MethodPost, wire.OrganizationGrantEndPath, req, &wire.EmptyRequest{})
}

// ManagedHostAccess reads the policy for the local signing installation.
func (k *Kernel) ManagedHostAccess(ctx context.Context) (wire.ManagedHostAccess, error) {
	return k.ManagedHostAccessAtEpoch(ctx, nil)
}

// ManagedHostAccessAtEpoch can bind a policy read to the caller's current directory session.
func (k *Kernel) ManagedHostAccessAtEpoch(ctx context.Context, directoryEpoch *uint64) (wire.ManagedHostAccess, error) {
	var reply wire.ManagedHostAccess
	active, err := k.activeTeamSession(directoryEpoch)
	if err != nil {
		return reply, err
	}
	err = k.deviceRequest(ctx, active, http.MethodPost, wire.ManagedHostAccessPath, wire.EmptyRequest{}, &reply)
	return reply, err
}
