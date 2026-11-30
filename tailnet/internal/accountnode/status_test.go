package accountnode

import (
	"testing"

	"quietdesk/account/kernel"

	"tailscale.com/health"
	"tailscale.com/tsconst"
)

func TestNodeProblemDistinguishesControlTLSFromOtherWarnings(t *testing.T) {
	state := &health.State{Warnings: map[health.WarnableCode]health.UnhealthyState{
		tsconst.HealthWarnableLoginState:          {Args: health.Args{health.ArgError: "unrecognized synthetic registration result"}},
		tsconst.HealthWarnableTLSConnectionFailed: {Args: health.Args{health.ArgServerName: "auxiliary.example"}},
	}}
	const control = "https://control.example"
	if problem := classifyProblem(state, control); problem != "" {
		t.Fatal("an unrecognized login error and an auxiliary TLS warning should leave status unchanged")
	}
	state.Warnings[tsconst.HealthWarnableTLSConnectionFailed] = health.UnhealthyState{Args: health.Args{health.ArgServerName: "control.example"}}
	if problem := classifyProblem(state, control); problem != kernel.NodeProblemControlUnavailable {
		t.Fatal("TLS failure to the configured control server was missed")
	}
}
