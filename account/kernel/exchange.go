package kernel

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"

	"quietdesk/account/wire"
)

const exchangeLifetime = 90 * time.Second
const credentialLifetime = 12 * time.Hour
const maxExchanges = 128

var errHandshake = Error{"handshake", "账号握手验证失败"}
var errCertExpired = Error{"cert_expired", "本机设备证书已过期，请连接账号服务续期"}

type ExchangeStart struct {
	Session string `json:"session"`
	Send    []byte `json:"send,omitempty"`
}

type ExchangeStep struct {
	Send     []byte             `json:"send,omitempty"`
	Done     bool               `json:"done"`
	Result   *ExchangeResult    `json:"result,omitempty"`
	Decision *ExchangeDecision  `json:"decision,omitempty"`
	Rejected *ExchangeRejection `json:"rejected,omitempty"`
}

type ExchangeCredential struct {
	ID         string               `json:"id"`
	Key        []byte               `json:"key"`
	Scope      wire.CredentialScope `json:"scope"`
	ExpiresAt  int64                `json:"exp"`
	Persistent bool                 `json:"persistent"`
}

type ExchangeTarget struct {
	UUID     string `json:"uuid"`
	NID      int    `json:"nid"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

type ExchangePeer struct {
	ExchangeTarget
	Account     string `json:"account"`
	SameAccount bool   `json:"sameAccount"`
}

type ExchangeDecision struct {
	Mode        string               `json:"mode"`
	Action      string               `json:"action"`
	Scope       wire.CredentialScope `json:"scope"`
	ExpiresAt   int64                `json:"exp"`
	ExpiresInMS int64                `json:"expiresInMs,omitempty"`
	Peer        ExchangePeer         `json:"peer"`
}

type ExchangeRejection struct {
	Reason     wire.ExchangeReason `json:"reason"`
	Message    string              `json:"message,omitempty"`
	RetryAfter int                 `json:"retryAfter,omitempty"`
}

type ExchangeResult struct {
	OK         bool                `json:"ok"`
	Credential *ExchangeCredential `json:"cred,omitempty"`
	Host       *ExchangeTarget     `json:"host,omitempty"`
	ExchangeRejection
}

type exchangePhase uint8

const (
	viewerWaitH1 exchangePhase = iota
	viewerWaitH2
	hostWaitV1
	hostWaitV2
	hostWaitDecision
)

type exchangeSession struct {
	phase           exchangePhase
	generation      uint64
	until           time.Time
	target          string
	mode            wire.ExchangeMode
	ephemeral       *ecdh.PrivateKey
	v1              []byte
	keys            wire.ExchangeKeys
	th1, th2        wire.Transcript
	peer            wire.Certificate
	localExpiry     int64
	decisionExpiry  int64
	busy            bool
	confirmRequired bool
}

func (s *exchangeSession) erase() {
	clear(s.keys.Viewer[:])
	clear(s.keys.Host[:])
	s.ephemeral = nil
	s.v1 = nil
}

func (k *Kernel) localExchangeLocked() (time.Time, error) {
	if k.closed || k.loggingOut || k.phase != LoggedIn || k.state.Account == nil || !k.maintenanceAllowed() {
		return time.Time{}, ErrNotLogged
	}
	now := k.client.now()
	if k.state.Certificate == "" || k.state.CertExp <= now.Unix() {
		return time.Time{}, errCertExpired
	}
	return now, nil
}

func (k *Kernel) newExchangeLocked(phase exchangePhase) (string, *exchangeSession, error) {
	k.pruneExchangesLocked()
	if len(k.exchanges) >= maxExchanges {
		return "", nil, Error{"unavailable", "本机账号握手过多，请稍后再试"}
	}
	var token [16]byte
	if _, err := io.ReadFull(k.random, token[:]); err != nil {
		return "", nil, ErrInternal
	}
	id := wire.EncodeB64U(token[:])
	if k.exchanges[id] != nil {
		return "", nil, ErrInternal
	}
	s := &exchangeSession{phase: phase, generation: k.generation, until: k.clock.Now().Add(exchangeLifetime), localExpiry: k.state.CertExp}
	k.exchanges[id] = s
	if !k.exchangeSweeping {
		k.exchangeSweeping = true
		k.startLocked(k.sweepExchanges)
	}
	return id, s, nil
}

func (k *Kernel) pruneExchangesLocked() {
	now := k.clock.Now()
	for id, s := range k.exchanges {
		if k.closed || s.generation != k.generation || !now.Before(s.until) {
			s.erase()
			delete(k.exchanges, id)
		}
	}
}

func (k *Kernel) sweepExchanges() {
	for {
		k.mu.Lock()
		k.pruneExchangesLocked()
		if len(k.exchanges) == 0 || k.closed {
			k.exchangeSweeping = false
			k.mu.Unlock()
			return
		}
		var soonest time.Time
		for _, s := range k.exchanges {
			if soonest.IsZero() || s.until.Before(soonest) {
				soonest = s.until
			}
		}
		delay := soonest.Sub(k.clock.Now())
		k.mu.Unlock()
		if !k.sleep(k.ctx, delay) {
			return
		}
	}
}

func (k *Kernel) takeExchangeLocked(id string, first, second exchangePhase) (*exchangeSession, error) {
	k.pruneExchangesLocked()
	s := k.exchanges[id]
	if s == nil {
		return nil, ErrNotFound
	}
	if s.busy || (s.phase != first && s.phase != second) {
		return nil, errHandshake
	}
	s.busy = true
	return s, nil
}

func (k *Kernel) endExchangeStepLocked(id string, s *exchangeSession, keep bool) {
	if keep {
		s.busy = false
		return
	}
	if k.exchanges[id] == s {
		delete(k.exchanges, id)
	}
	s.erase()
}

func (k *Kernel) CancelExchange(id string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if s := k.exchanges[id]; s != nil {
		s.erase()
		delete(k.exchanges, id)
	}
}

func (k *Kernel) ViewerStart(mode, uuid string) (ExchangeStart, error) {
	if mode != "account" || !wire.ValidDeviceUUID(uuid) {
		return ExchangeStart{}, ErrInvalid
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, err := k.localExchangeLocked(); err != nil {
		return ExchangeStart{}, err
	}
	if uuid == k.state.Identity.UUID {
		return ExchangeStart{}, ErrInvalid
	}
	ephemeral, err := ecdh.X25519().GenerateKey(k.random)
	if err != nil {
		return ExchangeStart{}, ErrInternal
	}
	hello := wire.ViewerHello{Mode: wire.ExchangeAccount, Target: uuid, Ephemeral: [32]byte(ephemeral.PublicKey().Bytes())}
	if _, err := io.ReadFull(k.random, hello.Nonce[:]); err != nil {
		return ExchangeStart{}, ErrInternal
	}
	frame, err := hello.MarshalBinary()
	if err != nil {
		return ExchangeStart{}, ErrInternal
	}
	id, s, err := k.newExchangeLocked(viewerWaitH1)
	if err != nil {
		return ExchangeStart{}, err
	}
	s.ephemeral, s.v1, s.target = ephemeral, slices.Clone(frame), uuid
	return ExchangeStart{Session: id, Send: frame}, nil
}

func (k *Kernel) verifyPeerLocked(token string, now time.Time) (wire.Certificate, ed25519.PublicKey, error) {
	keys, err := signingKeys(k.state.Info.CertKeys)
	if err != nil {
		return wire.Certificate{}, nil, errHandshake
	}
	cert, err := wire.VerifyCertificate(token, keys, k.state.Info.ServerID, now)
	if err != nil || cert.ExpiresAt <= now.Unix() || cert.ExpiresAt-cert.IssuedAt > int64(maximumCertificateLifetime.Seconds()) {
		return wire.Certificate{}, nil, errHandshake
	}
	key, err := cert.PublicKey()
	if err != nil {
		return wire.Certificate{}, nil, errHandshake
	}
	return cert, key, nil
}

func targetFromCert(peer wire.Certificate) ExchangeTarget {
	return ExchangeTarget{UUID: peer.DeviceUUID, NID: peer.NID, Name: peer.Name, Platform: peer.Platform}
}

func (k *Kernel) explicitlyRevokedLocked(peer wire.Certificate) bool {
	at, known := k.state.Revocations[peer.DeviceUUID]
	// Re-enrollment of the same key may supersede a tombstone after the server
	// confirms membership again. Old certificates remain denied.
	return known && (peer.IssuedAt <= at || k.directoryCheckedAt.IsZero() || !k.memberListedLocked(peer.DeviceUUID))
}

func (k *Kernel) ViewerStep(ctx context.Context, id string, frame []byte) (ExchangeStep, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now, err := k.localExchangeLocked()
	if err != nil {
		return ExchangeStep{}, err
	}
	s, err := k.takeExchangeLocked(id, viewerWaitH1, viewerWaitH2)
	if err != nil {
		return ExchangeStep{}, err
	}
	keep := false
	defer func() { k.endExchangeStepLocked(id, s, keep) }()
	if s.phase == viewerWaitH2 {
		result, err := wire.OpenH2(s.keys.Host, s.th2, frame)
		if err != nil {
			return ExchangeStep{}, errHandshake
		}
		if !result.OK {
			return ExchangeStep{Done: true, Result: &ExchangeResult{ExchangeRejection: rejection(result.Reason, result.RetryAfter)}}, nil
		}
		cred := result.Credential
		if cred.ID == "00000000-0000-0000-0000-000000000000" || cred.Scope != wire.ScopeFull || cred.Persistent ||
			cred.ExpiresAt <= now.Unix() || cred.ExpiresAt > min(s.localExpiry, s.peer.ExpiresAt) ||
			cred.ExpiresAt > now.Add(credentialLifetime+wire.CertificateClockTolerance).Unix() || k.explicitlyRevokedLocked(s.peer) {
			return ExchangeStep{}, errHandshake
		}
		key, err := cred.KeyBytes()
		if err != nil {
			return ExchangeStep{}, errHandshake
		}
		host := targetFromCert(s.peer)
		return ExchangeStep{Done: true, Result: &ExchangeResult{OK: true, Host: &host, Credential: &ExchangeCredential{
			ID: cred.ID, Key: key, Scope: cred.Scope, ExpiresAt: cred.ExpiresAt,
		}}}, nil
	}
	h1, core, err := wire.ParseHostHello(frame)
	if err != nil {
		return ExchangeStep{}, errHandshake
	}
	peer, sign, err := k.verifyPeerLocked(h1.Certificate, now)
	if err != nil || peer.DeviceUUID != s.target || peer.AccountID != k.state.Account.ID || k.explicitlyRevokedLocked(peer) {
		return ExchangeStep{}, errHandshake
	}
	th1, err := wire.Transcript1(s.v1, core)
	if err != nil || !wire.VerifyHostProof(sign, th1, h1.Signature) {
		return ExchangeStep{}, errHandshake
	}
	keys, err := wire.DeriveExchangeKeys(s.ephemeral, h1.Ephemeral, th1)
	if err != nil {
		return ExchangeStep{}, errHandshake
	}
	s.keys = keys
	active := k.sessionLocked(k.work)
	if !k.memberForExchange(ctx, active, peer) || k.exchanges[id] != s {
		return ExchangeStep{}, errHandshake
	}
	now, err = k.localExchangeLocked()
	if err != nil {
		return ExchangeStep{}, err
	}
	if peer.ExpiresAt <= now.Unix() {
		return ExchangeStep{}, errHandshake
	}
	private := k.state.Identity.privateKey()
	defer clear(private)
	signature, err := wire.SignViewerProof(private, th1)
	if err != nil {
		return ExchangeStep{}, ErrInternal
	}
	v2, err := wire.SealV2(s.keys.Viewer, th1, wire.ViewerProof{Certificate: k.state.Certificate, Signature: signature})
	clear(s.keys.Viewer[:])
	if err != nil {
		return ExchangeStep{}, ErrInternal
	}
	s.th2, err = wire.Transcript2(th1, v2)
	if err != nil {
		return ExchangeStep{}, ErrInternal
	}
	s.ephemeral, s.v1 = nil, nil
	s.phase, s.peer, s.localExpiry = viewerWaitH2, peer, k.state.CertExp
	if !k.clock.Now().Before(s.until) {
		return ExchangeStep{}, ErrNotFound
	}
	k.exchanges[id], keep = s, true
	return ExchangeStep{Send: v2}, nil
}

func (k *Kernel) HostStart() (ExchangeStart, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, err := k.localExchangeLocked(); err != nil {
		return ExchangeStart{}, err
	}
	id, _, err := k.newExchangeLocked(hostWaitV1)
	return ExchangeStart{Session: id}, err
}

func (k *Kernel) HostStep(ctx context.Context, id string, frame []byte) (ExchangeStep, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now, err := k.localExchangeLocked()
	if err != nil {
		return ExchangeStep{}, err
	}
	s, err := k.takeExchangeLocked(id, hostWaitV1, hostWaitV2)
	if err != nil {
		return ExchangeStep{}, err
	}
	keep := false
	defer func() { k.endExchangeStepLocked(id, s, keep) }()
	if s.phase == hostWaitV1 {
		h1, err := k.makeHostReplyLocked(s, frame)
		if err != nil {
			return ExchangeStep{}, err
		}
		s.phase = hostWaitV2
		k.exchanges[id], keep = s, true
		return ExchangeStep{Send: h1}, nil
	}
	proof, err := wire.OpenV2(s.keys.Viewer, s.th1, frame)
	clear(s.keys.Viewer[:])
	if err != nil {
		return ExchangeStep{}, errHandshake
	}
	s.th2, err = wire.Transcript2(s.th1, frame)
	if err != nil {
		return ExchangeStep{}, errHandshake
	}
	peer, key, err := k.verifyPeerLocked(proof.Certificate, now)
	if err != nil || !wire.VerifyViewerProof(key, s.th1, proof.Signature) {
		return encryptedRejection(s, wire.ExchangeUntrusted)
	}
	if s.mode != wire.ExchangeAccount {
		return encryptedRejection(s, wire.ExchangeUnsupported)
	}
	if peer.AccountID != k.state.Account.ID || !k.host.Sharing || !k.state.Settings.AccountDirect {
		return encryptedRejection(s, wire.ExchangeNotAllowed)
	}
	active := k.sessionLocked(k.work)
	member := k.memberForExchange(ctx, active, peer)
	if k.exchanges[id] != s || !k.sessionCurrentLocked(active) || ctx.Err() != nil {
		return ExchangeStep{}, errHandshake
	}
	if !member {
		return encryptedRejection(s, wire.ExchangeNotAllowed)
	}
	now = k.client.now()
	scopeEnd := min(now.Add(credentialLifetime).Unix(), s.localExpiry, peer.ExpiresAt)
	expiresInMS := time.Unix(scopeEnd, 0).Sub(now).Milliseconds()
	if expiresInMS <= 0 || !k.clock.Now().Before(s.until) ||
		!k.host.Sharing || !k.state.Settings.AccountDirect {
		return encryptedRejection(s, wire.ExchangeNotAllowed)
	}
	action := "approve"
	if k.state.Settings.ConfirmAccountDirect {
		action = "confirm"
	}
	s.phase, s.peer, s.decisionExpiry = hostWaitDecision, peer, scopeEnd
	s.confirmRequired = k.state.Settings.ConfirmAccountDirect
	k.exchanges[id], keep = s, true
	return ExchangeStep{Decision: &ExchangeDecision{
		Mode: "account", Action: action, Scope: wire.ScopeFull, ExpiresAt: scopeEnd, ExpiresInMS: expiresInMS,
		Peer: ExchangePeer{ExchangeTarget: targetFromCert(peer), Account: k.state.Account.DisplayName, SameAccount: true},
	}}, nil
}

func (k *Kernel) makeHostReplyLocked(s *exchangeSession, frame []byte) ([]byte, error) {
	v1, err := wire.ParseViewerHello(frame)
	if err != nil {
		return nil, errHandshake
	}
	target := k.state.Identity.UUID
	if v1.Mode == wire.ExchangeSecret {
		target = strconv.Itoa(k.state.Device.NID)
	}
	if v1.Target != target {
		return nil, errHandshake
	}
	ephemeral, err := ecdh.X25519().GenerateKey(k.random)
	if err != nil {
		return nil, ErrInternal
	}
	h1 := wire.HostHello{Ephemeral: [32]byte(ephemeral.PublicKey().Bytes()), Certificate: k.state.Certificate}
	if _, err := io.ReadFull(k.random, h1.Nonce[:]); err != nil {
		return nil, ErrInternal
	}
	core, err := h1.Core()
	if err != nil {
		return nil, ErrInternal
	}
	s.th1, err = wire.Transcript1(frame, core)
	if err != nil {
		return nil, errHandshake
	}
	s.keys, err = wire.DeriveExchangeKeys(ephemeral, v1.Ephemeral, s.th1)
	if err != nil {
		return nil, errHandshake
	}
	private := k.state.Identity.privateKey()
	defer clear(private)
	h1.Signature, err = wire.SignHostProof(private, s.th1)
	if err != nil {
		return nil, ErrInternal
	}
	s.mode, s.localExpiry = v1.Mode, k.state.CertExp
	return h1.MarshalBinary()
}

func rejection(reason wire.ExchangeReason, retryAfter int) ExchangeRejection {
	return ExchangeRejection{Reason: reason, Message: reason.Message(), RetryAfter: retryAfter}
}

func encryptedRejection(s *exchangeSession, reason wire.ExchangeReason) (ExchangeStep, error) {
	h2, err := wire.SealH2(s.keys.Host, s.th2, wire.HostResult{Reason: reason})
	if err != nil {
		return ExchangeStep{}, ErrInternal
	}
	return ExchangeStep{Done: true, Send: h2, Rejected: &ExchangeRejection{Reason: reason}}, nil
}

func (k *Kernel) HostFinish(id string, allow bool, cred *ExchangeCredential) (ExchangeStep, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now, err := k.localExchangeLocked()
	if err != nil {
		return ExchangeStep{}, err
	}
	s, err := k.takeExchangeLocked(id, hostWaitDecision, hostWaitDecision)
	if err != nil {
		return ExchangeStep{}, err
	}
	defer k.endExchangeStepLocked(id, s, false)
	if !allow {
		if cred != nil {
			return ExchangeStep{}, ErrInvalid
		}
		step, err := encryptedRejection(s, wire.ExchangeDenied)
		step.Rejected = nil
		return step, err
	}
	if !k.host.Sharing || !k.state.Settings.AccountDirect || s.decisionExpiry <= now.Unix() ||
		k.state.Settings.ConfirmAccountDirect && !s.confirmRequired || k.explicitlyRevokedLocked(s.peer) {
		return ExchangeStep{}, errHandshake
	}
	if cred == nil || len(cred.Key) != 32 || !wire.ValidUUID(cred.ID) || cred.ID == "00000000-0000-0000-0000-000000000000" ||
		cred.Scope != wire.ScopeFull || cred.Persistent || cred.ExpiresAt != s.decisionExpiry {
		return ExchangeStep{}, ErrInvalid
	}
	h2, err := wire.SealH2(s.keys.Host, s.th2, wire.HostResult{OK: true, Credential: &wire.Credential{
		ID: cred.ID, Key: wire.EncodeB64U(cred.Key), Scope: cred.Scope, ExpiresAt: cred.ExpiresAt,
	}})
	if err != nil {
		return ExchangeStep{}, ErrInternal
	}
	return ExchangeStep{Done: true, Send: h2}, nil
}

// Bound reuse when another request succeeds while the event stream is reconnecting.
const rosterFreshness = 5 * time.Second
const rosterTimeout = 1200 * time.Millisecond

type rosterCheck struct {
	done       chan struct{}
	err        error
	generation uint64
}

func (k *Kernel) memberListedLocked(uuid string) bool {
	for _, device := range k.state.Directory.Devices {
		if device.UUID == uuid {
			return true
		}
	}
	return false
}

// memberForExchange may wait for a shared roster refresh after a peer proves possession of its key.
// The caller enters with k.mu locked. The session and generation are checked again after the wait.
func (k *Kernel) memberForExchange(caller context.Context, active session, peer wire.Certificate) bool {
	if k.explicitlyRevokedLocked(peer) || caller.Err() != nil {
		return false
	}
	if !active.client.reachable.Load() {
		return true
	}
	fresh := !k.directoryCheckedAt.IsZero() && k.clock.Now().Sub(k.directoryCheckedAt) <= rosterFreshness
	if fresh && (k.memberListedLocked(peer.DeviceUUID) || peer.IssuedAt < k.directoryCheckedAt.Add(active.client.clockOffset()).Unix()) {
		return k.memberListedLocked(peer.DeviceUUID)
	}
	check := k.roster
	if check == nil || check.generation != active.generation {
		check = &rosterCheck{done: make(chan struct{}), generation: active.generation}
		k.roster = check
		k.startLocked(func() { k.refreshRoster(active, check) })
	}
	k.mu.Unlock()
	timer := time.NewTimer(rosterTimeout)
	defer timer.Stop()
	select {
	case <-check.done:
	case <-caller.Done():
	case <-active.ctx.Done():
	case <-timer.C:
	}
	k.mu.Lock()
	if !k.sessionCurrentLocked(active) || k.phase != LoggedIn || !k.maintenanceAllowed() || caller.Err() != nil ||
		k.explicitlyRevokedLocked(peer) {
		return false
	}
	select {
	case <-check.done:
		if check.err == nil {
			return k.memberListedLocked(peer.DeviceUUID)
		}
		return PublicError(check.err).Code == "network" || errors.Is(check.err, context.DeadlineExceeded)
	default:
		return !active.client.reachable.Load()
	}
}

func (k *Kernel) refreshRoster(active session, check *rosterCheck) {
	ctx, cancel := context.WithTimeout(active.ctx, rosterTimeout)
	defer cancel()
	active.ctx = ctx
	k.mu.Lock()
	before := k.directoryEpoch
	k.mu.Unlock()
	dir, err := k.fetchDirectory(active)
	if err != nil {
		k.handleSessionError(active, err)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	defer close(check.done)
	if k.roster == check {
		k.roster = nil
	}
	if err != nil {
		check.err = err
		return
	}
	if !k.sessionCurrentLocked(active) || before != k.directoryEpoch || dir.Rev < k.state.Directory.Rev {
		check.err = errDirectorySuperseded
		return
	}
	next := k.state
	k.updateDirectoryLocked(&next, dir, active.client.now().Unix())
	check.err = k.storeLocked(next)
	if check.err == nil {
		k.directoryCheckedAt = k.clock.Now()
	}
}
