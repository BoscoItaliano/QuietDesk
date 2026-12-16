package kernel

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"quietdesk/account/wire"
)

const (
	latencyProbeInterval      = 60 * time.Second
	latencyProbeRetryInterval = 15 * time.Second
	latencyProbeTimeout       = 3 * time.Second
	peerPingTimeout           = 800 * time.Millisecond
)

type lineLatencyState struct {
	controlURL string
	ms         int
	probedAt   time.Time
	cancel     context.CancelFunc
}

func (k *Kernel) hasPlatformNodeLocked(nodeID string) bool {
	if nodeID == "" {
		return false
	}
	for _, line := range k.state.Lines {
		if line.Kind == "platform" && line.NodeID == nodeID {
			return true
		}
	}
	return false
}

func (k *Kernel) effectivePublicNetworkLocked() (PublicNetworkSnapshot, bool) {
	hasMultiNode := k.state.PublicNetworkPolicy != nil
	if !hasMultiNode {
		for _, line := range k.state.Lines {
			if line.Kind == "platform" && line.NodeID != "" {
				hasMultiNode = true
				break
			}
		}
	}
	if !hasMultiNode {
		return PublicNetworkSnapshot{}, false
	}
	serverMode, serverFixed, allowOverride := k.state.PublicNetworkPolicy.Effective()
	snap := PublicNetworkSnapshot{
		Mode:                serverMode,
		FixedNodeID:         serverFixed,
		ServerMode:          serverMode,
		ServerFixedNodeID:   serverFixed,
		AllowClientOverride: allowOverride,
	}
	pref := k.state.PublicNetwork
	if allowOverride && pref.Mode != "" {
		switch pref.Mode {
		case wire.PublicNetworkModeAuto:
			snap.Mode = wire.PublicNetworkModeAuto
			snap.FixedNodeID = ""
			snap.Override = true
		case wire.PublicNetworkModeFixed:
			if pref.FixedNodeID != "" && k.hasPlatformNodeLocked(pref.FixedNodeID) {
				snap.Mode = wire.PublicNetworkModeFixed
				snap.FixedNodeID = pref.FixedNodeID
				snap.Override = true
			}
		}
	}
	return snap, true
}

func (k *Kernel) SetPublicNetworkMode(mode, fixedNodeID string) (PublicNetworkSnapshot, error) {
	mode = strings.TrimSpace(mode)
	fixedNodeID = strings.TrimSpace(fixedNodeID)
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, err := k.lineSessionLocked(); err != nil {
		return PublicNetworkSnapshot{}, err
	}
	if _, supported := k.effectivePublicNetworkLocked(); !supported {
		return PublicNetworkSnapshot{}, Error{"not_supported", "当前账号服务不支持多公共节点模式"}
	}
	_, _, allowOverride := k.state.PublicNetworkPolicy.Effective()
	var pref PublicNetworkPreference
	switch mode {
	case "":
		if fixedNodeID != "" {
			return PublicNetworkSnapshot{}, ErrInvalid
		}
	case wire.PublicNetworkModeAuto:
		if !allowOverride {
			return PublicNetworkSnapshot{}, Error{"not_allowed", "管理员已锁定公共网络节点模式"}
		}
		if fixedNodeID != "" {
			return PublicNetworkSnapshot{}, ErrInvalid
		}
		pref = PublicNetworkPreference{Mode: wire.PublicNetworkModeAuto}
	case wire.PublicNetworkModeFixed:
		if !allowOverride {
			return PublicNetworkSnapshot{}, Error{"not_allowed", "管理员已锁定公共网络节点模式"}
		}
		if !wire.ValidPublicNodeID(fixedNodeID) {
			return PublicNetworkSnapshot{}, ErrInvalid
		}
		found := false
		available := false
		for _, line := range k.state.Lines {
			if line.Kind == "platform" && line.NodeID == fixedNodeID {
				found = true
				available = line.Available
				break
			}
		}
		if !found {
			return PublicNetworkSnapshot{}, Error{"not_found", "未找到指定公共节点"}
		}
		if !available {
			return PublicNetworkSnapshot{}, Error{"invalid", "所选公共节点当前不可用"}
		}
		pref = PublicNetworkPreference{Mode: wire.PublicNetworkModeFixed, FixedNodeID: fixedNodeID}
	default:
		return PublicNetworkSnapshot{}, ErrInvalid
	}
	if pref != k.state.PublicNetwork {
		next := k.state
		next.PublicNetwork = pref
		if err := k.storeLocked(next); err != nil {
			return PublicNetworkSnapshot{}, err
		}
		k.invalidateLinesLocked()
		k.notifyLocked()
		k.signalPresence()
	}
	snap, _ := k.effectivePublicNetworkLocked()
	return snap, nil
}

func isInactiveFixedPlatform(pass linePass, line wire.Line) bool {
	return pass.hasPublicNetwork &&
		pass.publicNetwork.Mode == wire.PublicNetworkModeFixed &&
		pass.publicNetwork.FixedNodeID != "" &&
		line.Kind == "platform" &&
		line.NodeID != "" &&
		line.NodeID != pass.publicNetwork.FixedNodeID
}

func (k *Kernel) forgetLineProbeLocked(id string) {
	if cancel := k.lineLatencies[id].cancel; cancel != nil {
		cancel()
	}
	delete(k.lineLatencies, id)
}

func (k *Kernel) applyAndScheduleProbesLocked(pass linePass, update *lineUpdate) {
	if pass.active.ctx == nil {
		for id := range k.lineLatencies {
			k.forgetLineProbeLocked(id)
		}
		return
	}
	activeIDs := make(map[string]bool)
	now := k.clock.Now()
	lineByID := make(map[string]wire.Line, len(pass.lines))
	for _, line := range pass.lines {
		lineByID[line.ID] = line
	}
	for i := range update.views {
		view := &update.views[i]
		if view.Kind != "platform" || view.State != "running" || view.ControlURL == "" {
			continue
		}
		if view.NodeID == "" && k.probeLatency == nil {
			continue
		}
		activeIDs[view.ID] = true
		if k.lineLatencies == nil {
			k.lineLatencies = make(map[string]lineLatencyState)
		}
		st := k.lineLatencies[view.ID]
		if st.controlURL != view.ControlURL {
			k.forgetLineProbeLocked(view.ID)
			st = lineLatencyState{controlURL: view.ControlURL}
		}
		if st.ms > 0 {
			view.LatencyMs = st.ms
			for j := range update.presence {
				if update.presence[j].Line == view.ID {
					update.presence[j].LatencyMs = st.ms
				}
			}
		}
		interval := latencyProbeInterval
		if st.ms == 0 {
			interval = latencyProbeRetryInterval
		}
		if st.cancel == nil && (st.probedAt.IsZero() || !now.Before(st.probedAt.Add(interval))) {
			ctx, cancel := context.WithCancel(k.work)
			probeSession := k.sessionLocked(ctx)
			st.cancel = cancel
			k.lineLatencies[view.ID] = st
			line, ok := lineByID[view.ID]
			if !ok {
				line = wire.Line{ID: view.ID, Kind: view.Kind, Name: view.Name, NodeID: view.NodeID, ControlURL: view.ControlURL}
			}
			probeFn := k.probeLatency
			if probeFn == nil {
				probeFn = k.defaultProbeLatency
			}
			k.startLocked(func() {
				defer cancel()
				k.runLineProbe(probeSession, line, probeFn)
			})
		} else {
			k.lineLatencies[view.ID] = st
		}
	}
	for id := range k.lineLatencies {
		if !activeIDs[id] {
			k.forgetLineProbeLocked(id)
		}
	}
}

func (k *Kernel) runLineProbe(active session, line wire.Line, probeFn func(context.Context, wire.Line) (int, bool)) {
	probeCtx, cancel := context.WithTimeout(active.ctx, latencyProbeTimeout)
	defer cancel()
	ms, ok := probeFn(probeCtx, line)

	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.sessionCurrentLocked(active) {
		return
	}
	st, exists := k.lineLatencies[line.ID]
	if !exists || st.controlURL != line.ControlURL {
		return
	}
	st.cancel = nil
	st.probedAt = k.clock.Now()
	previous := st.ms
	if ok && ms > 0 {
		if ms > wire.MaxLineLatencyMs {
			ms = wire.MaxLineLatencyMs
		}
		if st.ms == 0 {
			st.ms = ms
		} else {
			st.ms = max(1, (st.ms*3+ms+2)/4)
		}
	}
	k.lineLatencies[line.ID] = st
	if st.ms == previous {
		return
	}
	updatedViews := false
	nextViews := slices.Clone(k.lineViews)
	for i := range nextViews {
		if nextViews[i].ID == line.ID && nextViews[i].State == "running" {
			nextViews[i].LatencyMs = st.ms
			updatedViews = true
		}
	}
	if updatedViews {
		k.lineViews = nextViews
	}
	updatedPresence := false
	nextPresence := slices.Clone(k.linePresence)
	for i := range nextPresence {
		if nextPresence[i].Line == line.ID {
			nextPresence[i].LatencyMs = st.ms
			updatedPresence = true
		}
	}
	if updatedPresence {
		k.linePresence = nextPresence
	}
	k.refreshLocked()
	if updatedPresence && latencyShiftSignificant(previous, st.ms) {
		k.signalPresence()
	}
}

func latencyShiftSignificant(before, after int) bool {
	if after <= 0 {
		return false
	}
	if before <= 0 {
		return true
	}
	diff := after - before
	if diff < 0 {
		diff = -diff
	}
	return diff >= 5 && diff*5 >= before
}

func (k *Kernel) defaultProbeLatency(ctx context.Context, line wire.Line) (int, bool) {
	if !wire.ValidServerURL(line.ControlURL, k.loopback) {
		return 0, false
	}
	probeURL := strings.TrimRight(line.ControlURL, "/") + "/derp/latency-check"
	var transport *http.Transport
	if k.source != nil {
		transport = k.source.Clone()
	} else {
		transport = http.DefaultTransport.(*http.Transport).Clone()
	}
	transport.MaxIdleConnsPerHost = 2
	transport.IdleConnTimeout = 10 * time.Second
	transport.DisableCompression = true
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   latencyProbeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	doOnce := func() (time.Duration, bool) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
		if err != nil {
			return 0, false
		}
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			return 0, false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode >= http.StatusInternalServerError {
			return 0, false
		}
		return time.Since(start), true
	}
	// First request warms TCP + TLS; second request measures true 1-RTT on the reused connection.
	first, ok := doOnce()
	if !ok {
		return 0, false
	}
	measured := first
	if second, ok := doOnce(); ok {
		measured = second
	}
	ms := int(measured.Round(time.Millisecond) / time.Millisecond)
	if ms < 1 {
		ms = 1
	}
	if ms > wire.MaxLineLatencyMs {
		ms = wire.MaxLineLatencyMs
	}
	return ms, true
}

type platformCandidate struct {
	lineID   string
	ip       netip.Addr
	viewerMs int
	hostMs   int
	probe    PeerProbe
}

func rankPlatformCandidates(ctx context.Context, pinger PeerPinger, candidates []platformCandidate) []platformCandidate {
	if len(candidates) <= 1 {
		return candidates
	}
	ranked := slices.Clone(candidates)
	if pinger != nil {
		pingCtx, cancel := context.WithTimeout(ctx, peerPingTimeout)
		var wg sync.WaitGroup
		for i := range ranked {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				if probe, err := pinger.PeerPing(pingCtx, ranked[idx].lineID, ranked[idx].ip); err == nil && probe.Reachable {
					ranked[idx].probe = probe
				}
			}(i)
		}
		wg.Wait()
		cancel()
	}
	slices.SortFunc(ranked, comparePlatformCandidates)
	return ranked
}

func comparePlatformCandidates(a, b platformCandidate) int {
	ta, tb := candidateTier(a), candidateTier(b)
	if ta != tb {
		if ta < tb {
			return -1
		}
		return 1
	}
	switch ta {
	case 0, 1:
		if a.probe.LatencyMs != b.probe.LatencyMs {
			if a.probe.LatencyMs == 0 {
				return 1
			}
			if b.probe.LatencyMs == 0 {
				return -1
			}
			if a.probe.LatencyMs < b.probe.LatencyMs {
				return -1
			}
			return 1
		}
		if a.viewerMs > 0 && a.hostMs > 0 && b.viewerMs > 0 && b.hostMs > 0 {
			if sumA, sumB := a.viewerMs+a.hostMs, b.viewerMs+b.hostMs; sumA != sumB {
				if sumA < sumB {
					return -1
				}
				return 1
			}
		}
	case 2:
		sumA, sumB := a.viewerMs+a.hostMs, b.viewerMs+b.hostMs
		if sumA != sumB {
			if sumA < sumB {
				return -1
			}
			return 1
		}
		maxA, maxB := max(a.viewerMs, a.hostMs), max(b.viewerMs, b.hostMs)
		if maxA != maxB {
			if maxA < maxB {
				return -1
			}
			return 1
		}
	case 3:
		latA, latB := max(a.viewerMs, a.hostMs), max(b.viewerMs, b.hostMs)
		if latA != latB {
			if latA < latB {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a.lineID, b.lineID)
}

func candidateTier(c platformCandidate) int {
	switch {
	case c.probe.Reachable && c.probe.Direct:
		return 0
	case c.probe.Reachable:
		return 1
	case c.viewerMs > 0 && c.hostMs > 0:
		return 2
	case c.viewerMs > 0 || c.hostMs > 0:
		return 3
	default:
		return 4
	}
}

func sameDirectoryLineEndpoints(a, b []wire.DirectoryLine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Line != b[i].Line || a[i].IP != b[i].IP {
			return false
		}
	}
	return true
}
