package web

import (
	"testing"

	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/relay"
)

func TestRelaySummary(t *testing.T) {
	var p relayPage
	if s := p.Summary(); s != (relaySummary{}) {
		t.Fatal(s)
	}
	p.Rows = []relayRow{
		{State: "ready", Node: relay.Node{UsageConfigured: true, Beat: relay.Beat{Devices: 8, Tunnels: 2}}, Usage: relay.DailyUsage{TCP: 200, UDP: 300}},
		{State: "draining", Node: relay.Node{Beat: relay.Beat{Devices: 7, Tunnels: 3}}, Usage: relay.DailyUsage{TCP: 900}},
		{State: "stale", Node: relay.Node{UsageConfigured: true, Beat: relay.Beat{Devices: 20, Tunnels: 10}}, Usage: relay.DailyUsage{UDP: 100}},
	}
	if s := p.Summary(); s.Fresh || s.Devices != 0 || s.Tunnels != 0 || s.Usage.Bytes != 600 || !s.Usage.Reported {
		t.Fatal(s)
	}
	p.Rows[0].BeatFresh = true
	p.Rows[1].BeatFresh = true
	if s := p.Summary(); !s.Fresh || s.Devices != 15 || s.Tunnels != 5 || s.Total != 3 || s.Healthy != 1 || s.Attention() != 2 {
		t.Fatal(s)
	}
	p.Rows = []relayRow{{BeatFresh: true}}
	if s := p.Summary(); !s.Fresh || s.Usage.Reported {
		t.Fatal(s)
	}
}

func TestNetworkSummary(t *testing.T) {
	var p networkPage
	if s := p.Summary(); s != (networkSummary{}) {
		t.Fatal(s)
	}
	p.Instances = []lines.Instance{
		{ID: "a", Enabled: true, Drain: true, AccountCount: 8, ReservedAccounts: 2, MaxAccounts: 20, MaxNodes: 100, Health: lines.Health{CheckedAt: 1, Failures: 2, Nodes: 80}},
		{ID: "b", Enabled: true, MaxActiveGrants: 10, MaxAccounts: 30, MaxNodes: 200, Health: lines.Health{CheckedAt: 1, Failures: 3, Nodes: 20}},
		{ID: "c", Enabled: true, Health: lines.Health{CheckedAt: 1, PolicyFailed: true}},
		{ID: "d", Enabled: true},
		{ID: "e", Health: lines.Health{CheckedAt: 1}},
	}
	p.GrantCounts = map[string]int{"a": 3, "b": 7, "c": 6}
	s := p.Summary()
	if s.Total != 5 || s.Healthy != 1 || s.Attention() != 4 || s.Accounts != 10 || s.MaxAccounts != 50 || s.Nodes != 100 || s.MaxNodes != 300 || s.GrantsEnabled || s.Grants != 0 || s.MaxGrants != 0 {
		t.Fatal(s)
	}
	p.Instances[0].GrantsEnabled = true
	p.Instances[0].MaxActiveGrants = 12
	p.Instances[1].GrantsEnabled = true
	if s := p.Summary(); !s.GrantsEnabled || s.Grants != 10 || s.MaxGrants != 22 {
		t.Fatal(s)
	}
}
