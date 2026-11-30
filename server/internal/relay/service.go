// Package relay owns trusted platform relay inventory, probes and ticket signing.
package relay

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/store"
)

const (
	healthInterval  = time.Minute
	healthLifetime  = 2 * healthInterval
	hostTicketTTL   = 24 * time.Hour
	viewerTicketTTL = 5 * time.Minute
)

type Health struct {
	CheckedAt    int64    `json:"checkedAt"`
	Version      string   `json:"version,omitempty"`
	Ticket       bool     `json:"ticket,omitempty"`
	UDP          bool     `json:"udp,omitempty"`
	Info         bool     `json:"info,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	SignerKID    string   `json:"signerKID,omitempty"`
}

type Node struct {
	ID, Name, Address, Region string
	CertSHA256                *string
	Enabled                   bool
	Health                    Health
}

type Service struct {
	DB       *sql.DB
	Ring     keys.Ring
	ServerID string
}

func (n Node) State(now time.Time) string {
	switch {
	case !n.Enabled:
		return "disabled"
	case n.Health.CheckedAt == 0:
		return "unchecked"
	case n.Health.CheckedAt <= now.Add(-healthLifetime).Unix():
		return "stale"
	case n.Health.Ticket:
		return "ready"
	case n.Health.Info || n.Health.Version != "":
		return "no-ticket"
	default:
		return "failed"
	}
}

func (s *Service) TicketKeys(ctx context.Context) ([]wire.SigningKey, error) {
	_, tickets, err := s.Ring.PublicKeys(ctx)
	return tickets, err
}

const nodeFields = `id,name,address,region,cert_sha256,enabled,health_json`

type scanner interface{ Scan(...any) error }

func readNode(row scanner) (Node, error) {
	var node Node
	var raw []byte
	if err := row.Scan(&node.ID, &node.Name, &node.Address, &node.Region, &node.CertSHA256, &node.Enabled, &raw); err != nil {
		return node, err
	}
	return node, json.Unmarshal(raw, &node.Health)
}

func (s *Service) List(ctx context.Context) ([]Node, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+nodeFields+` FROM relay_nodes ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []Node
	for rows.Next() {
		node, err := readNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}

func (s *Service) Get(ctx context.Context, id string) (Node, error) {
	return readNode(s.DB.QueryRowContext(ctx, `SELECT `+nodeFields+` FROM relay_nodes WHERE id=?`, id))
}

func (s *Service) Upsert(ctx context.Context, node Node) (Node, error) {
	node, err := normalize(node)
	if err != nil {
		return Node{}, err
	}
	var saved Node
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var err error
		saved, err = readNode(tx.QueryRowContext(ctx, `INSERT INTO relay_nodes(id,name,address,region,cert_sha256,enabled)
			VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,address=excluded.address,
			region=excluded.region,cert_sha256=excluded.cert_sha256,enabled=excluded.enabled,
			health_json=CASE WHEN address=excluded.address AND cert_sha256 IS excluded.cert_sha256 AND enabled=excluded.enabled
			THEN health_json ELSE '{}' END RETURNING `+nodeFields,
			node.ID, node.Name, node.Address, node.Region, node.CertSHA256, node.Enabled))
		if err != nil {
			return err
		}
		return (audit.Log{Clock: s.Ring.Clock}).Write(ctx, tx, audit.Entry{ActorKind: "service", ActorID: s.ServerID, Action: "relay.upsert", Target: node.ID})
	})
	return saved, err
}

func (s *Service) Delete(ctx context.Context, id string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var removed string
		if err := tx.QueryRowContext(ctx, `DELETE FROM relay_nodes WHERE id=? RETURNING id`, id).Scan(&removed); err != nil {
			return err
		}
		return (audit.Log{Clock: s.Ring.Clock}).Write(ctx, tx, audit.Entry{ActorKind: "service", ActorID: s.ServerID, Action: "relay.delete", Target: removed})
	})
}

func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var changed string
		if err := tx.QueryRowContext(ctx, `UPDATE relay_nodes SET enabled=?,health_json=CASE WHEN enabled=? THEN health_json ELSE '{}' END
			WHERE id=? RETURNING id`, enabled, enabled, id).Scan(&changed); err != nil {
			return err
		}
		return (audit.Log{Clock: s.Ring.Clock}).Write(ctx, tx, audit.Entry{ActorKind: "service", ActorID: s.ServerID,
			Action: "relay.enabled", Target: changed, Detail: map[string]any{"enabled": enabled}})
	})
}

// Ready finds the lowest usable node or a specific node containing a live registration.
func (s *Service) Ready(ctx context.Context, db store.DBTX, preferred string) (Node, error) {
	return readNode(db.QueryRowContext(ctx, `SELECT `+nodeFields+` FROM relay_nodes
		WHERE enabled=1 AND json_extract(health_json,'$.ticket')=1 AND json_extract(health_json,'$.checkedAt')>?
		AND (?='' OR id=?) ORDER BY id LIMIT 1`, s.Ring.Clock.Now().Add(-healthLifetime).Unix(), preferred, preferred))
}

func (s *Service) Available(ctx context.Context) (bool, error) {
	_, err := s.Ready(ctx, s.DB, "")
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) Issue(ctx context.Context, tx *sql.Tx, node Node, kind wire.TicketKind, device, target string) (wire.RelayTicketResponse, error) {
	ticket, _, err := s.issue(ctx, tx, node, kind, device, target)
	return ticket, err
}

func (s *Service) issue(ctx context.Context, tx *sql.Tx, node Node, kind wire.TicketKind, device, target string) (wire.RelayTicketResponse, string, error) {
	ttl := viewerTicketTTL
	if kind == wire.TicketHost {
		ttl = hostTicketTTL
	}
	exp := s.Ring.Clock.Now().Add(ttl).Unix()
	ticket, kid, err := s.Ring.SignTicketWithKeyID(ctx, tx, wire.RelayTicket{Version: 1, Issuer: s.ServerID,
		Node: node.ID, Kind: kind, DeviceUUID: device, Target: target, ExpiresAt: exp})
	if err != nil {
		return wire.RelayTicketResponse{}, "", err
	}
	if target == "" {
		target = device
	}
	return wire.RelayTicketResponse{RelayRoute: wire.RelayRoute{Node: node.ID, Endpoint: node.Address,
		CertSHA256: node.CertSHA256, DeviceID: target, Ticket: ticket}, Exp: exp}, kid, nil
}
