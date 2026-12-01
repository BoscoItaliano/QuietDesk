package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/updater"
)

func TestWebAdminUpgradeCheckTriggerAndRoleFences(t *testing.T) {
	f := newFixture(t, false)
	ipcDir := t.TempDir()

	manifestBytes, _ := json.Marshal(map[string]any{
		"mediaType": "application/vnd.oci.image.index.v1+json",
		"annotations": map[string]string{
			"org.opencontainers.image.version":  "9.9.0",
			"org.opencontainers.image.revision": "abcdef0123456789",
		},
		"manifests": []map[string]any{
			{
				"mediaType": "application/vnd.oci.image.manifest.v1+json",
				"digest":    "sha256:" + strings.Repeat("d", 64),
				"platform":  map[string]string{"os": "linux", "architecture": "amd64"},
			},
			{
				"mediaType": "application/vnd.oci.image.manifest.v1+json",
				"digest":    "sha256:" + strings.Repeat("e", 64),
				"platform":  map[string]string{"os": "linux", "architecture": "arm64"},
			},
		},
	})
	sum := sha256.Sum256(manifestBytes)
	remoteDigest := "sha256:" + hex.EncodeToString(sum[:])

	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/nxiaok/quietdesk-server/manifests/latest" {
			w.Header().Set("Docker-Content-Digest", remoteDigest)
			_, _ = w.Write(manifestBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer reg.Close()

	regClient := reg.Client()
	regClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	f.service.Updater.IPCDir = ipcDir
	f.service.Updater.Registry = &updater.RegistryClient{
		HTTPClient:  regClient,
		RegistryURL: reg.URL,
		Now:         f.clock,
	}

	runningDigest := "sha256:" + strings.Repeat("1", 64)
	if err := updater.WriteAtomicJSON(ipcDir, updater.StatusFile, updater.DaemonStatus{
		UpdatedAt:      f.clock().Unix(),
		ContainerID:    "a1b2c3d4e5f6",
		ContainerName:  "quietdesk-account-quietdesk-server-1",
		ContainerImage: updater.DefaultImageRepo + ":latest",
		RunningDigest:  runningDigest,
		AllowedRepo:    updater.DefaultImageRepo,
		State:          updater.StateIdle,
	}); err != nil {
		t.Fatal(err)
	}

	root := newBrowser(f)
	setupCSRF := hidden(t, root.get("/setup", http.StatusOK).body, "csrf")
	root.post("/setup", url.Values{
		"csrf":     {setupCSRF},
		"username": {"upgrade-root"},
		"password": {syntheticPass},
		"origin":   {"https://desk.example.test"},
	}, http.StatusSeeOther)

	// Regular admin and user must be denied access to /admin/upgrade and /admin/upgrade/status.
	adminAcct, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{Username: "ops-admin", Password: syntheticPass}, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	userAcct, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{Username: "normal-user", Password: syntheticPass}, "user", "")
	if err != nil {
		t.Fatal(err)
	}

	adminBrowser := newBrowser(f)
	adminBrowser.login(adminAcct.Username, syntheticPass, "")
	adminBrowser.get("/admin/upgrade", http.StatusForbidden)
	adminBrowser.get("/admin/upgrade/status", http.StatusForbidden)

	userBrowser := newBrowser(f)
	userBrowser.login(userAcct.Username, syntheticPass, "")
	userBrowser.get("/admin/upgrade", http.StatusForbidden)
	userBrowser.get("/admin/upgrade/status", http.StatusForbidden)

	// Superadmin checks remote image and triggers soft upgrade.
	view := root.get("/admin/upgrade", http.StatusOK)
	if !strings.Contains(view.body, "在线就绪") || !strings.Contains(view.body, "v9.9.0") || !strings.Contains(view.body, "立即软升级至 v9.9.0") {
		t.Fatal("upgrade page did not display online daemon and discovered v9.9.0 image")
	}
	csrf := hidden(t, view.body, "csrf")

	checked := root.post("/admin/upgrade", url.Values{"csrf": {csrf}, "action": {"check"}}, http.StatusOK)
	if !strings.Contains(checked.body, "检测到 GitHub 新版本镜像：v9.9.0") {
		t.Fatal("explicit check action did not report discovered v9.9.0 image")
	}

	// Reject stale/mismatched digest.
	stale := root.post("/admin/upgrade", url.Values{
		"csrf":   {csrf},
		"action": {"apply"},
		"digest": {"sha256:" + strings.Repeat("0", 64)},
	}, http.StatusOK)
	if !strings.Contains(stale.body, "目标镜像摘要已变化") {
		t.Fatal("stale digest was not rejected")
	}

	applied := root.post("/admin/upgrade", url.Values{
		"csrf":   {csrf},
		"action": {"apply"},
		"digest": {remoteDigest},
	}, http.StatusOK)
	if !strings.Contains(applied.body, "已下发软升级指令") {
		t.Fatal("upgrade trigger did not render confirmation")
	}

	var queued updater.UpgradeRequest
	if err := updater.ReadJSON(ipcDir, updater.RequestFile, &queued); err != nil {
		t.Fatalf("expected queued request.json: %v", err)
	}
	if queued.Digest != remoteDigest || queued.TargetVersion != "9.9.0" || queued.ImageRepo != updater.DefaultImageRepo {
		t.Fatalf("unexpected queued request: %+v", queued)
	}

	statusResp := root.get("/admin/upgrade/status", http.StatusOK)
	var statusSnap updater.Snapshot
	if err := json.Unmarshal([]byte(statusResp.body), &statusSnap); err != nil {
		t.Fatalf("invalid status JSON: %v", err)
	}
	if !statusSnap.DaemonBusy || !statusSnap.DaemonOnline {
		t.Fatalf("expected busy online snapshot after queueing request: %+v", statusSnap)
	}

	auditPage := root.get("/admin/audit?q=admin.system.upgrade", http.StatusOK)
	if !strings.Contains(auditPage.body, "admin.system.upgrade") || !strings.Contains(auditPage.body, remoteDigest[:20]) {
		t.Fatal("audit page did not record admin.system.upgrade")
	}
}
