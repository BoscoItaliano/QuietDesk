package accountnode

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strconv"
)

// PublicDERPCounter reads the successful DERP egress of one tsnet instance. Reading
// the local metrics endpoint also works when the peer changes path mid-session.
func (c *Controller) PublicDERPCounter(ctx context.Context, id string) (boot, origin string, total int64, err error) {
	c.mu.Lock()
	line, err := c.running(id)
	if err != nil || line.config.Kind != "platform" {
		c.mu.Unlock()
		return "", "", 0, errors.New("public node is not running")
	}
	local := line.helper.Local
	boot, origin = line.usageBoot, line.config.ControlURL
	c.mu.Unlock()

	raw, err := local.UserMetrics(ctx)
	if err != nil {
		return "", "", 0, err
	}
	total, err = derpOutboundBytes(raw)
	return boot, origin, total, err
}

// PublicDirectCounter reads the peer-to-peer egress of the same tsnet instance, which never
// crosses a DERP node. It is reported next to the DERP counter so a direct session is not shown as idle.
func (c *Controller) PublicDirectCounter(ctx context.Context, id string) (int64, error) {
	c.mu.Lock()
	line, err := c.running(id)
	if err != nil || line.config.Kind != "platform" {
		c.mu.Unlock()
		return 0, errors.New("public node is not running")
	}
	local := line.helper.Local
	c.mu.Unlock()

	raw, err := local.UserMetrics(ctx)
	if err != nil {
		return 0, err
	}
	v4, err4 := outboundBytes(raw, "direct_ipv4")
	v6, err6 := outboundBytes(raw, "direct_ipv6")
	if err4 != nil && err6 != nil {
		return 0, err4
	}
	return v4 + min(v6, math.MaxInt64-v4), nil
}

func derpOutboundBytes(metrics []byte) (int64, error) { return outboundBytes(metrics, "derp") }

func outboundBytes(metrics []byte, path string) (int64, error) {
	name := `tailscaled_outbound_bytes_total{path="` + path + `"} `
	for line := range bytes.Lines(metrics) {
		if value, ok := bytes.CutPrefix(line, []byte(name)); ok {
			n, err := strconv.ParseUint(string(bytes.TrimSpace(value)), 10, 63)
			return int64(n), err
		}
	}
	return 0, errors.New("egress counter unavailable: " + path)
}
