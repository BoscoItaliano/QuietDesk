package kernel_test

import (
	"net/netip"
	"testing"

	"quietdesk/account/kernel"
)

func TestRoutesUseOnLinkPrefixesBeforeOtherLines(t *testing.T) {
	k, f := lineTestKernel(t, lineFixtureOptions{hideInterfaces: true})
	waitLineCheck(t, "directory and platform line", func() bool { return len(k.Snapshot().Devices) == 2 && lineState(k) == "running" })
	f.nodes.SetPeer(netip.MustParseAddr("100.64.0.51"), true)

	// .4 and .5 are on-link; the other advertised v4 address (.6) is on a different /31.
	if err := k.SetHost(kernel.HostStatus{LANPrefixes: []netip.Prefix{
		netip.MustParsePrefix("192.168.3.5/31"), netip.MustParsePrefix("fd00::a/64"),
	}}); err != nil {
		t.Fatal(err)
	}
	plan, err := k.Routes(routePeer)
	if err != nil || len(plan.Routes) != 4 || plan.Routes[0].Host != "192.168.3.4" ||
		plan.Routes[1].Host != "192.168.3.5" || plan.Routes[2].Host != "fd00::14" || plan.Routes[3].Kind != "line" {
		t.Fatalf("unexpected local routes and fallback: %+v, %v", plan.Routes, err)
	}

	if err := k.SetHost(kernel.HostStatus{LANPrefixes: []netip.Prefix{netip.MustParsePrefix("192.168.3.129/25")}}); err != nil {
		t.Fatal(err)
	}
	plan, err = k.Routes(routePeer)
	if err != nil || len(plan.Routes) != 1 || plan.Routes[0].Kind != "line" {
		t.Fatalf("different subnet should use the account line: %+v, %v", plan.Routes, err)
	}
}
