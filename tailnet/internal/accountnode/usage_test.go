package accountnode

import "testing"

func TestReadOnlySuccessfulOutboundDERP(t *testing.T) {
	const direct = "tailscaled_outbound_bytes_total{path=\"direct_ipv4\"} 1000\n"
	const inbound = "tailscaled_inbound_bytes_total{path=\"derp\"} 333\n"
	if _, err := derpOutboundBytes([]byte(direct + inbound)); err == nil {
		t.Fatal("missing DERP egress should be unavailable")
	}
	n, err := derpOutboundBytes([]byte(direct + "tailscaled_outbound_bytes_total{path=\"derp\"} 17\n" + inbound))
	if n != 17 || err != nil {
		t.Fatalf("DERP bytes = %d, %v", n, err)
	}
}
