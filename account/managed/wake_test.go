package managed

import (
	"path/filepath"
	"testing"
	"time"

	"quietdesk/account/wire"
)

func TestManagedWakePausesWhenNetworkIdentityChangesAndWhenStopped(t *testing.T) {
	path := t.TempDir()
	binding := "configured network"
	r := Runtime{
		Private: path, Control: path, Public: path,
		state:  &enrollment{Wake: &windowsWake{Site: "synthetic site", Interface: "LAN", Binding: binding}},
		status: Status{Machine: &wire.ManagedMachineStatus{State: wire.MachineBound, ManagedMachinePresence: wire.ManagedMachinePresence{OnlineUntil: time.Now().Add(time.Minute).Unix()}}},
		WakeBinding: func(name string) (string, error) {
			if name != "LAN" {
				t.Fatalf("configuration tried another interface: %q", name)
			}
			return "alternate network with the same IPv4 prefix", nil
		},
	}

	r.runWake(t.Context())
	if r.status.WakeIssue != "站点接口已变化，请重新绑定" || r.bridge != nil {
		t.Fatalf("changed network did not suppress runtime claims: %+v", r.status)
	}
	if err := r.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	var view Status
	if err := Read(filepath.Join(path, "status.json"), &view); err != nil || view.WakeIssue != "受管服务已停止代发" {
		t.Fatalf("stop did not publish pause: %+v, %v", view, err)
	}
}
