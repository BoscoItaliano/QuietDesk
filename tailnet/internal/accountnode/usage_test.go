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

func TestReadDirectEgressOfBothFamilies(t *testing.T) {
	metrics := []byte("tailscaled_outbound_bytes_total{path=\"direct_ipv4\"} 1000\n" +
		"tailscaled_outbound_bytes_total{path=\"direct_ipv6\"} 24\n" +
		"tailscaled_outbound_bytes_total{path=\"derp\"} 17\n")
	v4, _ := outboundBytes(metrics, "direct_ipv4")
	v6, _ := outboundBytes(metrics, "direct_ipv6")
	if v4 != 1000 || v6 != 24 {
		t.Fatalf("direct bytes = %d, %d", v4, v6)
	}
}
