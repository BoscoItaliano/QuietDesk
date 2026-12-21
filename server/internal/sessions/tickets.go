package sessions

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/relay"
)

func (s *Service) Ticket(ctx context.Context, actor auth.Actor, request wire.RelayTicketRequest) (response wire.RelayTicketResponse, err error) {
	if request.Node != "" && (!wire.ValidRelayNodeID(request.Node) || request.AvoidNode != "" || request.Session != "") {
		return response, badRequest
	}
	if request.AvoidNode != "" && (request.Kind != wire.TicketHost || !wire.ValidRelayNodeID(request.AvoidNode)) {
		return response, badRequest
	}
	if len(request.AvoidNodes) > 0 {
		if request.Kind != wire.TicketHost || request.Node != "" || len(request.AvoidNodes) > wire.MaxPlatformRelays {
			return response, badRequest
		}
		for i, id := range request.AvoidNodes {
			if !wire.ValidRelayNodeID(id) || slices.Contains(request.AvoidNodes[:i], id) {
				return response, badRequest
			}
		}
	}
	switch request.Kind {
	case wire.TicketHost:
		if request.Target != "" || request.Session != "" {
			return response, badRequest
		}
	case wire.TicketViewer:
		if request.Target != "" && request.Session == "" {
			if !wire.ValidDeviceUUID(request.Target) {
				return response, badRequest
			}
		} else if request.Target != "" || !wire.ValidSessionID(request.Session) {
			return response, badRequest
		}
	default:
		return response, badRequest
	}
	err = s.transaction(ctx, func(tx *sql.Tx, lookup presence.Lookup) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		var node relay.Node
		var alternative *wire.RelayCandidate
		var target auth.Actor
		if request.Node != "" && !settings.ClientRouteSwitch {
			return notAllowed
		}
		switch {
		case request.Kind == wire.TicketHost:
			local, err := findParty(ctx, tx, "WHERE d.uuid=?", actor.DeviceUUID)
			if err != nil {
				return err
			}
			if !local.capable {
				return notAllowed
			}
			if !settings.PlatformRelay {
				return relayUnavailable
			}
			if request.Node != "" {
				report, ok := lookup(actor.AccountID, actor.DeviceUUID, local.epoch)
				if !ok || !switchableHost(report) {
					return relayUnavailable
				}
				node, err = s.Relay.Ready(ctx, tx, request.Node, "")
				if errors.Is(err, sql.ErrNoRows) {
					return relayUnavailable
				}
				if err != nil {
					return err
				}
			} else if request.AvoidNode != "" {
				node, err = s.Relay.Replacement(ctx, tx, actor.DeviceUUID, request.AvoidNode, request.AvoidNodes...)
				if errors.Is(err, sql.ErrNoRows) {
					return relayUnavailable
				}
				if err != nil {
					return err
				}
			} else if report, visible := lookup(actor.AccountID, actor.DeviceUUID, local.epoch); visible && report.Relay != nil && !slices.Contains(request.AvoidNodes, report.Relay.Node) {
				node, err = s.readyRelay(ctx, tx, report)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if node.ID == "" {
				node, alternative, err = s.Relay.InitialHost(ctx, tx, actor.DeviceUUID, request.AvoidNodes...)
				if errors.Is(err, sql.ErrNoRows) {
					return relayUnavailable
				}
				if err != nil {
					return err
				}
			}
		case request.Target != "":
			host, err := findParty(ctx, tx, "WHERE d.uuid=?", request.Target)
			if errors.Is(err, sql.ErrNoRows) || err == nil && (!host.active || host.actor.AccountID != actor.AccountID) {
				return notFound
			}
			if err != nil {
				return err
			}
			if !host.capable {
				return notAllowed
			}
			if !settings.PlatformRelay {
				return relayUnavailable
			}
			report, online := lookup(host.actor.AccountID, host.actor.DeviceUUID, host.epoch)
			if !online {
				return relayUnavailable
			}
			if request.Node != "" {
				if actor.DeviceUUID == request.Target || !switchableHost(report) ||
					(report.Relay.Node != request.Node && !slices.Contains(report.Relay.Additional, request.Node)) {
					return relayUnavailable
				}
				node, err = s.Relay.Ready(ctx, tx, request.Node, "")
			} else {
				node, err = s.readyRelay(ctx, tx, report)
			}
			if errors.Is(err, sql.ErrNoRows) {
				return relayUnavailable
			}
			if err != nil {
				return err
			}
			target = host.actor
		default:
			x, err := readSession(ctx, tx, request.Session)
			if err != nil {
				return err
			}
			viewer, host, err := x.parties(ctx, tx)
			if err != nil {
				return err
			}
			if !x.live(s.Clock.Now().Unix()) || x.role(actor, viewer, host) != "viewer" || !host.matches(x.host, x.hostEpoch) {
				return notFound
			}
			if !settings.IDConnect || !host.in || !viewer.out {
				return notAllowed
			}
			if !settings.PlatformRelay || !x.relayNode.Valid {
				return relayUnavailable
			}
			report, online := host.target(lookup)
			if !online || report.Relay == nil || report.Relay.Node != x.relayNode.String {
				return relayUnavailable
			}
			node, err = s.readyRelay(ctx, tx, report)
			if errors.Is(err, sql.ErrNoRows) {
				return relayUnavailable
			}
			if err != nil {
				return err
			}
			target = host.actor
		}
		response, err = s.Relay.Issue(ctx, tx, node, request.Kind, actor, target, settings.Relay)
		response.Alternative = alternative
		return err
	})
	return response, err
}

func switchableHost(report presence.Online) bool {
	return report.Sharing && report.AccountDirect && report.Relay != nil && report.Relay.Online && report.Relay.Switchable
}

// RelayNodes exposes names only. The host resolves a requested ID through its
// own authenticated ticket endpoint and retains its existing registration.
func (s *Service) RelayNodes(ctx context.Context, actor auth.Actor, request wire.RelayNodesRequest) (wire.RelayNodesResponse, error) {
	var response wire.RelayNodesResponse
	if !wire.ValidDeviceUUID(request.Target) || request.Target == actor.DeviceUUID ||
		request.Node != "" && !wire.ValidRelayNodeID(request.Node) {
		return response, badRequest
	}
	wake := false
	err := s.transaction(ctx, func(tx *sql.Tx, lookup presence.Lookup) error {
		if err := auth.RequireActive(ctx, tx, actor); err != nil {
			return err
		}
		settings, err := config.Read(ctx, tx)
		if err != nil {
			return err
		}
		if !settings.PlatformRelay || !settings.ClientRouteSwitch {
			return notAllowed
		}
		host, err := findParty(ctx, tx, "WHERE d.uuid=?", request.Target)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (!host.active || host.actor.AccountID != actor.AccountID) {
			return notFound
		}
		if err != nil {
			return err
		}
		report, online := lookup(actor.AccountID, request.Target, host.epoch)
		if !online || !host.capable || !switchableHost(report) {
			return relayUnavailable
		}
		response.Nodes = []wire.RelayNodeOption{}
		if request.Node == "" {
			nodes, err := s.Relay.ListIn(ctx, tx)
			if err != nil {
				return err
			}
			for _, node := range nodes {
				if node.State(s.Clock.Now()) == "ready" {
					response.Nodes = append(response.Nodes, wire.RelayNodeOption{ID: node.ID, Name: node.Name, Region: node.Region})
				}
			}
			return nil
		}
		if _, err := s.Relay.Ready(ctx, tx, request.Node, ""); errors.Is(err, sql.ErrNoRows) {
			return relayUnavailable
		} else if err != nil {
			return err
		}
		if report.Relay.Node == request.Node || slices.Contains(report.Relay.Additional, request.Node) {
			return nil
		}
		if len(report.Relay.Additional) >= wire.MaxAdditionalRelays {
			return relayUnavailable
		}
		if wait := s.Limiter.Allow(ratelimit.Key{Scope: "relay-switch", Value: request.Target}, config.Bucket{Count: wire.MaxAdditionalRelays, Seconds: 60}); wait > 0 {
			return auth.Limited(wait)
		}
		wake = true
		return s.Events.Publish(ctx, tx, events.Notification{AccountID: actor.AccountID, DeviceUUID: request.Target,
			Type: wire.EventRelayRequested, Data: wire.RelayRegistrationRequest{Node: request.Node, ExpiresAt: s.Clock.Now().Unix() + 20}})
	})
	if stream, ok := s.Events.(interface{ WakeDevice(string, string) }); ok && wake && err == nil {
		stream.WakeDevice(actor.AccountID, request.Target)
	}
	return response, err
}
