package web

import (
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/relay"
)

type monitorStatus struct {
	Total, Healthy int
}

func (s monitorStatus) Attention() int { return s.Total - s.Healthy }

type relaySummary struct {
	monitorStatus
	Fresh            bool
	Devices, Tunnels int
	Usage            trafficAmount
}

func (p relayPage) Summary() relaySummary {
	var s relaySummary
	s.Total = len(p.Rows)
	for _, r := range p.Rows {
		if r.State == "ready" {
			s.Healthy++
		}
		if r.BeatFresh {
			s.Fresh = true
			s.Devices += r.Beat.Devices
			s.Tunnels += r.Beat.Tunnels
		}
		if r.UsageConfigured {
			s.Usage.Reported = true
			s.Usage.Bytes = relay.SumUsage(s.Usage.Bytes, r.Usage.Bytes())
		}
	}
	return s
}

type networkSummary struct {
	monitorStatus
	Accounts, MaxAccounts, Nodes, MaxNodes int
	GrantsEnabled                          bool
	Grants, MaxGrants                      int
}

func networkHealthy(i lines.Instance) bool {
	return i.Enabled && i.Health.Failures < 3 && !i.Health.PolicyFailed && i.Health.CheckedAt != 0
}

func (p networkPage) Summary() networkSummary {
	var s networkSummary
	s.Total = len(p.Instances)
	for _, i := range p.Instances {
		if networkHealthy(i) {
			s.Healthy++
		}
		s.Accounts += i.OccupiedAccounts()
		s.MaxAccounts += i.MaxAccounts
		s.Nodes += i.Health.Nodes
		s.MaxNodes += i.MaxNodes
		if i.GrantsEnabled {
			s.GrantsEnabled = true
			s.Grants += p.GrantCounts[i.ID]
			s.MaxGrants += i.MaxActiveGrants
		}
	}
	return s
}
