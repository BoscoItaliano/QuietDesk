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

func TestNodeProblemUsesHTTPStatusInsteadOfRegistrationResponseText(t *testing.T) {
	warnings := map[health.WarnableCode]health.UnhealthyState{}
	state := &health.State{Warnings: warnings}
	const control = "https://control.example"
	warnings[tsconst.HealthWarnableLoginState] = health.UnhealthyState{
		Args: health.Args{health.ArgError: "register request: http 403: connection refused"},
	}
	if problem := classifyProblem(state, control); problem != "" {
		t.Fatalf("HTTP rejection body reported as a network problem: %s", problem)
	}
	warnings[tsconst.HealthWarnableLoginState] = health.UnhealthyState{
		Args: health.Args{health.ArgError: "register request: http 503: service unavailable"},
	}
	if problem := classifyProblem(state, control); problem != kernel.NodeProblemControlUnavailable {
		t.Fatalf("HTTP 503 reported as %q", problem)
	}
}

func TestNodeProblemRecognizesWindowsControlDialFailures(t *testing.T) {
	for _, tc := range []struct {
		detail string
		want   string
	}{
		{`fetch control key: Get "https://control.example/key": dial tcp 127.0.0.1:443: connectex: No connection could be made because the target machine actively refused it.`, kernel.NodeProblemControlUnavailable},
		{`register request: Post "https://control.example/register": dial tcp [::1]:443: connectex: 由于目标计算机积极拒绝，无法连接。`, kernel.NodeProblemControlUnavailable},
		{"register request: http 403: connectex: connection refused", ""},
	} {
		state := &health.State{Warnings: map[health.WarnableCode]health.UnhealthyState{
			tsconst.HealthWarnableLoginState: {Args: health.Args{health.ArgError: tc.detail}},
		}}
		if got := classifyProblem(state, "https://control.example"); got != tc.want {
			t.Errorf("classifyProblem(%q) = %q, want %q", tc.detail, got, tc.want)
		}
	}
}

func TestRunningNodeIsDisconnectedOnlyWithoutControlOrDERP(t *testing.T) {
	state := &health.State{Warnings: map[health.WarnableCode]health.UnhealthyState{tsconst.HealthWarnableLoginState: {}}}
	if isDisconnected(state) || isDisconnected(&health.State{}) {
		t.Fatal("an unrelated warning marked the node disconnected")
	}
	state.Warnings[tsconst.HealthWarnableNotInMapPoll] = health.UnhealthyState{}
	if !isDisconnected(state) {
		t.Fatal("a lost control connection was missed")
	}
}
