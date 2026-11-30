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
	ctx, cancel := context.WithTimeout(c.lifetime, time.Second)
	defer cancel()
	watcher, err := line.helper.Local.WatchIPNBus(ctx, ipn.NotifyInitialHealthState)
	if err != nil {
		return ""
	}
	defer watcher.Close()
	status, err := watcher.Next()
	if err != nil || status.Health == nil {
		return ""
	}
	return classifyProblem(status.Health, line.config.ControlURL)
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
		if strings.HasPrefix(detail, "fetch control key: ") || strings.HasPrefix(detail, "register request: ") {
			if strings.HasSuffix(detail, "connection refused") || strings.HasSuffix(detail, "no such host") ||
				strings.HasSuffix(detail, "network is unreachable") || strings.HasSuffix(detail, "no route to host") ||
				strings.HasSuffix(detail, "i/o timeout") || strings.HasSuffix(detail, "context deadline exceeded") ||
				strings.HasSuffix(detail, "client.timeout exceeded while awaiting headers)") ||
				strings.HasPrefix(detail, "fetch control key: 503 ") || strings.HasPrefix(detail, "register request: http 503:") {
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
