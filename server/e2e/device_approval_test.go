package e2e

import (
	"strings"
	"testing"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
)

func TestLiveAccountDeviceApprovalWithTwoKernels(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	owner, err := f.service.Accounts.CreateAccount(ctx, accounts.NewAccount{Username: "live-approval-owner", Password: password}, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := f.service.Accounts.CreateAccount(ctx, accounts.NewAccount{Username: "live-approval-other", Password: password}, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE accounts SET device_approval_required=1 WHERE id=?`, owner.ID); err != nil {
		t.Fatal(err)
	}
	first := openKernel(t, f.url, "Confirmed synthetic device")
	second := openKernel(t, f.url, "Pending synthetic device")
	other := openKernel(t, f.url, "Another account's device")
	for _, input := range []struct {
		install  installation
		username string
	}{{first, owner.Username}, {other, outsider.Username}} {
		if err := input.install.LoginPassword(kernel.PasswordLogin{Username: input.username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, input.install.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && len(s.Devices) == 1 })
	}
	if err := second.LoginPassword(kernel.PasswordLogin{Username: owner.Username, Password: password}); err != nil {
		t.Fatal(err)
	}
	waiting := waitSnapshot(t, second.Kernel, func(s kernel.Snapshot) bool { return s.Login.Stage == "waitingApproval" })
	if waiting.Phase != kernel.LoggingIn || waiting.Account != nil || waiting.Login.Message != "等待已登录设备或网页批准" || len(waiting.Devices) != 0 {
		t.Fatal("candidate exposed account directory or credentials during approval")
	}
	waitSnapshot(t, first.Kernel, func(s kernel.Snapshot) bool { return hasNotice(s, "deviceApproval") && len(s.Devices) == 1 })
	approvals, err := first.DeviceApprovals(ctx)
	if err != nil || len(approvals.Approvals) != 1 || approvals.Approvals[0].Name != "Pending synthetic device" {
		t.Fatalf("signed owner could not discover approval: %v", err)
	}
	if result, err := other.DeviceApprovals(ctx); err != nil || len(result.Approvals) != 0 {
		t.Fatal("other account discovered pending enrollment")
	}
	id := approvals.Approvals[0].ID
	if err := other.DecideDeviceApproval(ctx, id, true); kernel.PublicError(err).Code != string(wire.CodeNotFound) {
		t.Fatal("signed device from another account could act on approval")
	}
	if err := first.DecideDeviceApproval(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	view := waitSnapshot(t, second.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && len(s.Devices) == 2 })
	waitSnapshot(t, first.Kernel, func(s kernel.Snapshot) bool {
		return peerPresent(s.Devices, view.Device.UUID, "Pending synthetic device", "")
	})
	if view.Account.ID != owner.ID || view.Device.CertExp == 0 || !strings.Contains(f.logs.String(), "HTTP request") {
		t.Fatal("approved device did not receive an actual scoped certificate or directory")
	}
}
