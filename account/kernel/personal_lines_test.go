package kernel_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/nodetest"
	"quietdesk/account/wire"
)

const (
	headscalePersonalID = "ln_personal0001"
	tailscalePersonalID = "ln_personal0002"
	personalFixtureKey  = "synthetic-personal-enrollment-token"
	personalAddress     = "100.64.0.92"
)

func (f *lineFixture) servePersonal(w http.ResponseWriter, r *http.Request, id, action string, now int64) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.personal, func(line wire.Line) bool { return line.ID == id })
	if i < 0 || !f.personal[i].Available {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	line := f.personal[i]
	switch action {
	case "enroll":
		if line.Enrollment == "interactive" {
			return wire.LineEnrollResponse{Mode: "interactive"}
		}
		expiry := now + 600
		if line.CredentialExpiresAt != nil {
			expiry = *line.CredentialExpiresAt
		}
		return wire.LineEnrollResponse{Mode: "authKey", AuthKey: personalFixtureKey, ExpiresAt: expiry, ControlURL: line.ControlURL}
	case "node":
		var request wire.LineNodeRequest
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.IP != personalAddress || request.Hostname != "quietdesk-fixture" {
			w.WriteHeader(http.StatusBadRequest)
			return nil
		}
		f.personalReported[id]++
		return wire.LineNodeResponse{OK: true, Verified: false}
	default:
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
}

func (f *lineFixture) updatePersonal(lines ...wire.Line) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.personal = lines
	f.clock.advance(16 * time.Second)
}

func (f *lineFixture) personalReports(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.personalReported[id]
}

type personalTestNodes struct {
	*nodetest.Controller
	mu        sync.Mutex
	browser   map[string]string
	webStarts int
	keyStarts map[string]int
}

func (n *personalTestNodes) Login(line, key string) (kernel.NodeStatus, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if line != headscalePersonalID && line != tailscalePersonalID {
		return n.Controller.Login(line, key)
	}
	if key == "" {
		n.webStarts++
		state := kernel.NodeStatus{State: "NeedsLogin", AuthURL: n.browser[line]}
		n.Controller.SetStatus(line, state)
		return state, nil
	}
	if key != personalFixtureKey {
		return kernel.NodeStatus{}, errors.New("personal fixture received unexpected key")
	}
	n.keyStarts[line]++
	return n.Controller.Login(line, key)
}

func (n *personalTestNodes) counts(line string) (browser, key int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.webStarts, n.keyStarts[line]
}

func personalFixtureOptions(lines []wire.Line, browser map[string]string, nodes **personalTestNodes) lineFixtureOptions {
	return lineFixtureOptions{personal: lines, nodeController: func(controller *nodetest.Controller) kernel.NodeController {
		*nodes = &personalTestNodes{Controller: controller, browser: browser, keyStarts: make(map[string]int)}
		return *nodes
	}}
}

func snapshotLine(k *kernel.Kernel, id string) (result kernel.LineSnapshot, found bool) {
	for _, line := range k.Snapshot().Lines {
		if line.ID == id {
			return line, true
		}
	}
	return result, false
}

func TestPersonalManagedAndSharedEnrollment(t *testing.T) {
	expiry := time.Now().Add(24 * time.Hour).Unix()
	headscale := wire.Line{ID: headscalePersonalID, Kind: "headscale", Name: "Personal Headscale",
		ControlURL: "https://tailnet.example.test/control", Enrollment: "managed", Priority: 10, Available: true}
	tailscale := wire.Line{ID: tailscalePersonalID, Kind: "tailscale", Name: "Personal Tailscale",
		Enrollment: "shared_key", Priority: 9, Available: true, CredentialExpiresAt: &expiry}
	var nodes *personalTestNodes
	k, f := lineTestKernel(t, personalFixtureOptions([]wire.Line{headscale, tailscale}, nil, &nodes))
	for _, line := range []wire.Line{headscale, tailscale} {
		waitLineCheck(t, "personal enrollment and unverified node report", func() bool {
			view, _ := snapshotLine(k, line.ID)
			return view.State == "running" && view.IP == personalAddress && f.personalReports(line.ID) == 1
		})
		view, _ := snapshotLine(k, line.ID)
		if view.AuthURL != "" || view.ControlURL != line.ControlURL || view.Message != "" {
			t.Fatal("incorrect online personal line snapshot")
		}
		if browser, keys := nodes.counts(line.ID); browser != 0 || keys != 1 {
			t.Fatal("line did not use exactly one automatic key attempt")
		}
		if err := k.StartLineLogin(line.ID); !errors.Is(err, kernel.ErrInvalid) {
			t.Fatal("non-interactive login accepted")
		}
	}
	view, _ := snapshotLine(k, tailscalePersonalID)
	if view.CredentialExpiresAt == nil || *view.CredentialExpiresAt != expiry {
		t.Fatal("shared key expiry not exposed")
	}

	headscale.ControlURL = "https://replacement.example.test/control"
	f.updatePersonal(headscale, tailscale)
	waitLineCheck(t, "old personal control node removal before new controller", func() bool {
		return f.personalReports(headscale.ID) == 2 &&
			called(f, "ensure", func(call nodetest.Call) bool { return call.Line == headscale.ID && call.Origin == headscale.ControlURL })
	})
	oldLogout, oldRemove, newEnsure := -1, -1, -1
	for i, call := range f.nodes.Calls() {
		if call.Line != headscale.ID {
			continue
		}
		switch call.Operation {
		case "logout":
			oldLogout = i
		case "remove":
			oldRemove = i
		case "ensure":
			if call.Origin == headscale.ControlURL {
				newEnsure = i
			}
		}
	}
	if oldLogout < 0 || oldLogout >= oldRemove || oldRemove >= newEnsure {
		t.Fatal("old control identity survived an origin change")
	}
	headscale.Available, headscale.Reason = false, "disabled"
	f.updatePersonal(headscale, tailscale)
	waitLineCheck(t, "permission disable removes personal node", func() bool {
		item, _ := snapshotLine(k, headscale.ID)
		return item.State == "unavailable" && item.Message == "此线路已停用"
	})
	calls := f.nodes.Calls()
	last := slices.IndexFunc(calls[newEnsure:], func(call nodetest.Call) bool {
		return call.Operation == "remove" && call.Line == headscale.ID
	})
	if last < 0 {
		t.Fatal("service permission disable left personal node behind")
	}
}

func TestPersonalInteractiveLoginRequiresExplicitActionAndSafeOrigin(t *testing.T) {
	for _, scenario := range []struct {
		name, id, kind, control, browser string
		ok                               bool
	}{
		{"Headscale origin", headscalePersonalID, "headscale", "https://hs.example.test/control", "https://hs.example.test/register/device", true},
		{"Headscale wrong port", headscalePersonalID, "headscale", "https://hs.example.test:7443/control", "https://hs.example.test/register/device", false},
		{"Tailscale official", tailscalePersonalID, "tailscale", "", "https://login.tailscale.com/a/device", true},
		{"Tailscale deceptive host", tailscalePersonalID, "tailscale", "", "https://login.tailscale.com.example.test/a/device", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			line := wire.Line{ID: scenario.id, Kind: scenario.kind, Name: "Browser fixture",
				ControlURL: scenario.control, Enrollment: "interactive", Priority: 10, Available: true}
			var nodes *personalTestNodes
			k, f := lineTestKernel(t, personalFixtureOptions([]wire.Line{line}, map[string]string{line.ID: scenario.browser}, &nodes))
			waitLineCheck(t, "interactive login waits for explicit request", func() bool {
				view, _ := snapshotLine(k, line.ID)
				return view.State == "needsLogin" && view.AuthURL == ""
			})
			nodes.SetStatus(line.ID, kernel.NodeStatus{State: "NeedsLogin", AuthURL: scenario.browser})
			if browser, keys := nodes.counts(line.ID); browser != 0 || keys != 0 || f.personalReports(line.ID) != 0 {
				t.Fatal("interactive line started enrolling without a request")
			}
			if err := k.StartLineLogin(line.ID); err != nil {
				t.Fatal(err)
			}
			if !scenario.ok {
				waitLineCheck(t, "invalid browser URL rejected", func() bool {
					view, _ := snapshotLine(k, line.ID)
					return view.State == "error" && view.AuthURL == "" && view.Message == wire.ErrInvalidTailnetAuthURL.Error()
				})
				return
			}
			waitLineCheck(t, "validated browser URL", func() bool {
				view, _ := snapshotLine(k, line.ID)
				return view.State == "needsLogin" && view.AuthURL == scenario.browser
			})
			nodes.SetStatus(line.ID, kernel.NodeStatus{State: "NeedsMachineAuth", AuthURL: scenario.browser})
			waitLineCheck(t, "waiting on administrator", func() bool {
				view, _ := snapshotLine(k, line.ID)
				return view.State == "needsApproval" && view.AuthURL == ""
			})
			nodes.SetStatus(line.ID, kernel.NodeStatus{State: "Running", IP: personalAddress})
			waitLineCheck(t, "running without stale browser URL", func() bool {
				view, _ := snapshotLine(k, line.ID)
				return view.State == "running" && view.AuthURL == "" && f.personalReports(line.ID) == 1
			})
			if err := k.StartLineLogin(line.ID); err != nil {
				t.Fatal(err)
			}
			if browser, keys := nodes.counts(line.ID); browser != 1 || keys != 0 {
				t.Fatal("unexpected browser or automatic enrollment attempt")
			}
		})
	}
}

func TestPersonalAvailabilityDiagnostics(t *testing.T) {
	for _, scenario := range []struct{ problem, expectation string }{
		{kernel.NodeProblemInvalidKey, "入网密钥无效或已过期"},
		{kernel.NodeProblemControlUnavailable, "无法连接组网控制服务器"},
	} {
		t.Run(scenario.problem, func(t *testing.T) {
			line := wire.Line{ID: headscalePersonalID, Kind: "headscale", Name: "Health fixture",
				Enrollment: "managed", ControlURL: "https://control.example.test", Priority: 10, Available: true}
			var nodes *personalTestNodes
			k, _ := lineTestKernel(t, personalFixtureOptions([]wire.Line{line}, nil, &nodes))
			waitLineCheck(t, "initial personal line enrollment", func() bool {
				view, _ := snapshotLine(k, line.ID)
				return view.State == "running"
			})
			nodes.SetStatus(line.ID, kernel.NodeStatus{State: "Starting", Problem: scenario.problem})
			waitLineCheck(t, "specific personal-line failure", func() bool {
				view, _ := snapshotLine(k, line.ID)
				return view.State == "error" && view.Message == scenario.expectation && view.IP == "" && view.AuthURL == ""
			})
		})
	}
}
