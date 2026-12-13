package accountnode

import (
	"context"
	"net/url"
	"strings"
	"time"

	"quietdesk/account/kernel"

	"tailscale.com/health"
	"tailscale.com/ipn"
	"tailscale.com/tsconst"
)

func (c *Controller) nodeProblem(line *entry) string {
	state := c.nodeHealth(line)
	if state == nil {
		return ""
	}
	return classifyProblem(state, line.config.ControlURL)
}

// nodeDisconnected reports a running node whose control connection or DERP connections are all down.
// The client raises these warnings only after its own grace period, so a brief flap is not reported.
func (c *Controller) nodeDisconnected(line *entry) bool {
	state := c.nodeHealth(line)
	return state != nil && isDisconnected(state)
}

func isDisconnected(state *health.State) bool {
	for _, code := range []health.WarnableCode{tsconst.HealthWarnableNotInMapPoll, tsconst.HealthWarnableNoDERPConnection} {
		if _, ok := state.Warnings[code]; ok {
			return true
		}
	}
	return false
}

func (c *Controller) nodeHealth(line *entry) *health.State {
	ctx, cancel := context.WithTimeout(c.lifetime, time.Second)
	defer cancel()
	// The pinned LocalBackend emits an initial notification only when another
	// initial bit is also set. Request the state so health arrives in that snapshot.
	watcher, err := line.helper.Local.WatchIPNBus(ctx, ipn.NotifyInitialState|ipn.NotifyInitialHealthState)
	if err != nil {
		return nil
	}
	defer watcher.Close()
	status, err := watcher.Next()
	if err != nil {
		return nil
	}
	return status.Health
}

func classifyProblem(state *health.State, controlURL string) string {
	login := state.Warnings[tsconst.HealthWarnableLoginState].Args[health.ArgError]
	if len(login) <= 4096 {
		// The pinned client reports registration verdicts as text inside the login warning.
		detail := strings.ToLower(strings.TrimSpace(login))
		switch detail {
		case "invalid authkey", "invalid auth key", "invalid pre auth key",
			"auth-key expired", "auth key expired", "authkey expired",
			"auth-key has already been used", "authkey already used":
			return kernel.NodeProblemInvalidKey
		}
		if strings.HasPrefix(detail, "fetch control key: 503 ") || strings.HasPrefix(detail, "register request: http 503:") {
			return kernel.NodeProblemControlUnavailable
		}
		// Match HTTP client errors separately from text supplied in an HTTP response.
		if strings.HasPrefix(detail, "fetch control key: get \"") || strings.HasPrefix(detail, "register request: post \"") {
			// Windows localizes the socket error after the ConnectEx operation name.
			if strings.Contains(detail, ": connectex: ") ||
				strings.HasSuffix(detail, "connection refused") || strings.HasSuffix(detail, "no such host") ||
				strings.HasSuffix(detail, "network is unreachable") || strings.HasSuffix(detail, "no route to host") ||
				strings.HasSuffix(detail, "i/o timeout") || strings.HasSuffix(detail, "context deadline exceeded") ||
				strings.HasSuffix(detail, "client.timeout exceeded while awaiting headers)") {
				return kernel.NodeProblemControlUnavailable
			}
		}
	}
	server := state.Warnings[tsconst.HealthWarnableTLSConnectionFailed].Args[health.ArgServerName]
	if server == "" {
		return ""
	}
	if controlURL == "" {
		if server == "controlplane.tailscale.com" || server == "login.tailscale.com" {
			return kernel.NodeProblemControlUnavailable
		}
	} else if control, err := url.Parse(controlURL); err == nil && strings.EqualFold(control.Hostname(), server) {
		return kernel.NodeProblemControlUnavailable
	}
	return ""
}
