package kernel

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"quietdesk/account/wire"
)

type PlatformRelaySnapshot struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Region     string `json:"region,omitempty"`
	State      string `json:"state"`
	Enabled    bool   `json:"enabled"`
	Registered bool   `json:"registered,omitempty"`
}

// Optional inventory must never invalidate the public network policy.
func parsePlatformRelays(raw json.RawMessage) []wire.PlatformRelayNode {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('[') {
		return nil
	}
	var nodes []wire.PlatformRelayNode
	seen := map[string]bool{}
	for i := 0; i < wire.MaxPlatformRelays && decoder.More(); i++ {
		var entry struct {
			ID     string  `json:"id"`
			Name   string  `json:"name"`
			Region string  `json:"region"`
			State  *string `json:"state"`
		}
		if decoder.Decode(&entry) != nil || !wire.ValidRelayNodeID(entry.ID) || !wire.ValidDeviceName(entry.Name) || seen[entry.ID] ||
			utf8.RuneCountInString(entry.Region) > 64 || strings.ContainsFunc(entry.Region, unicode.IsControl) || entry.State == nil || len(*entry.State) > 32 {
			continue
		}
		seen[entry.ID] = true
		nodes = append(nodes, wire.PlatformRelayNode{ID: entry.ID, Name: entry.Name, Region: entry.Region, State: *entry.State})
	}
	return nodes
}

func (k *Kernel) relayDisabledLocked(node string) bool {
	return k.state.Info.Features.PlatformRelayList && k.state.DisabledPlatformRelays[node]
}

func (k *Kernel) usingRelayLocked(node string) bool {
	return k.hostRelayTicket != nil && k.hostRelayTicket.Node == node || k.platformRelay != nil && k.platformRelay.Node == node || slices.Contains(k.extraRelays, node)
}

func (k *Kernel) relayReasonLocked(node string) string {
	if !k.relayDisabledLocked(node) {
		return ""
	}
	name := node
	for _, n := range k.platformRelays {
		if n.ID == node {
			name = n.Name
			break
		}
	}
	return "对方登记的平台中继节点「" + name + "」已在本机停用"
}

func (k *Kernel) SetPlatformRelayEnabled(node string, enabled bool) error {
	if !wire.ValidRelayNodeID(node) {
		return ErrInvalid
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, err := k.lineSessionLocked(); err != nil {
		return err
	}
	if !k.state.Info.Features.PlatformRelayList || !slices.ContainsFunc(k.platformRelays, func(n wire.PlatformRelayNode) bool { return n.ID == node }) {
		return ErrNotFound
	}
	if enabled == !k.state.DisabledPlatformRelays[node] {
		return nil
	}
	next := k.state
	next.DisabledPlatformRelays = map[string]bool{}
	for _, n := range k.platformRelays {
		if n.ID != node && k.state.DisabledPlatformRelays[n.ID] {
			next.DisabledPlatformRelays[n.ID] = true
		}
	}
	if !enabled {
		next.DisabledPlatformRelays[node] = true
	}
	if err := k.storeLocked(next); err != nil {
		return err
	}
	if !enabled {
		delete(k.relayRequests, node)
		if k.usingRelayLocked(node) {
			k.relayEpoch++
			k.clearPlatformRelayLocked()
			k.signalPresence()
		}
		k.refreshLocked()
	}
	return nil
}

var noEnabledRelay = Error{"not_found", "本机启用的平台中继节点当前均不可用"}

func (k *Kernel) relayCandidateLocked(target wire.DirectoryDevice, ticketRelay bool) (bool, string) {
	if !ticketRelay || !k.state.Info.Features.PlatformRelay || target.Relay == nil || !target.Relay.Online {
		return false, ""
	}
	reason := k.relayReasonLocked(target.Relay.Node)
	return reason == "", reason
}
