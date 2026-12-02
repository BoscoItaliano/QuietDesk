package accountnode

import (
	"bytes"
	"context"
	"errors"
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

func derpOutboundBytes(metrics []byte) (int64, error) {
	const name = `tailscaled_outbound_bytes_total{path="derp"} `
	for line := range bytes.Lines(metrics) {
		if value, ok := bytes.CutPrefix(line, []byte(name)); ok {
			n, err := strconv.ParseUint(string(bytes.TrimSpace(value)), 10, 63)
			return int64(n), err
		}
	}
	return 0, errors.New("DERP egress counter unavailable")
}
