package kernel

import (
	"testing"

	"quietdesk/account/wire"
)

func TestPublicLinePermissionAndInstanceMessages(t *testing.T) {
	line := wire.Line{Kind: "platform", Reason: "disabled"}
	if got := lineReason(line); got != "账号无权使用公共网络" {
		t.Fatalf("an unassigned account denied permission received %q", got)
	}
	line.ControlURL = "https://headscale.example.test"
	if got := lineReason(line); got != "公共网络实例已停用" {
		t.Fatalf("a disabled assigned instance received %q", got)
	}
	line.Reason = "unhealthy"
	if got := lineReason(line); got != "公共网络实例暂不可用" {
		t.Fatalf("an unhealthy assigned instance received %q", got)
	}
}
