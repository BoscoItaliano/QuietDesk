package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSemverAndHasUpdate(t *testing.T) {
	digestA := "sha256:" + strings.Repeat("a", 64)
	digestB := "sha256:" + strings.Repeat("b", 64)

	if cmp, ok := CompareSemver("0.7.4", "0.7.3"); !ok || cmp != 1 {
		t.Fatalf("expected 0.7.4 > 0.7.3, got %d %v", cmp, ok)
	}
	if cmp, ok := CompareSemver("v0.7.3", "0.7.3"); !ok || cmp != 0 {
		t.Fatalf("expected v0.7.3 == 0.7.3, got %d %v", cmp, ok)
	}
	if _, ok := CompareSemver("0.07.3", "0.7.3"); ok {
		t.Fatal("accepted leading zero in semver")
	}

	if !HasUpdate("0.7.3", "1111", digestA, RemoteImage{Digest: digestB, Version: "0.7.4", Revision: "2222"}) {
		t.Fatal("expected newer semver to report update available")
	}
	if HasUpdate("0.7.4", "2222", digestB, RemoteImage{Digest: digestB, Version: "0.7.4", Revision: "2222"}) {
		t.Fatal("matching digest must not report update")
	}
	if HasUpdate("0.7.5", "3333", digestA, RemoteImage{Digest: digestB, Version: "0.7.4", Revision: "2222"}) {
		t.Fatal("older remote semver must not report downgrade as update")
	}
	if !HasUpdate("0.7.3", "1111", digestA, RemoteImage{Digest: digestB, Version: "0.7.3", Revision: "2222"}) {
		t.Fatal("rebuilt same semver with newer digest should report update")
	}
}

func TestRegistryCheckLatestAuthAndBlobRedirect(t *testing.T) {
	var leakedAuthOnCDN bool
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leakedAuthOnCDN = true
			http.Error(w, "unexpected auth header on CDN", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"created": "2026-12-01T06:00:00Z",
			"config": map[string]any{
				"Labels": map[string]string{
					"org.opencontainers.image.version":  "0.8.0",
					"org.opencontainers.image.revision": "deadbeef12345678",
				},
			},
		})
	}))
	defer cdn.Close()

	cfgDigest := "sha256:" + strings.Repeat("c", 64)
	subManifestBytes, _ := json.Marshal(map[string]any{
		"mediaType": "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"digest":    cfgDigest,
		},
	})
	subSum := sha256.Sum256(subManifestBytes)
	subDigest := "sha256:" + hex.EncodeToString(subSum[:])

	indexBytes, _ := json.Marshal(map[string]any{
		"mediaType": "application/vnd.oci.image.index.v1+json",
		"manifests": []map[string]any{
			{
				"mediaType": "application/vnd.oci.image.manifest.v1+json",
				"digest":    subDigest,
				"platform":  map[string]string{"os": "linux", "architecture": "amd64"},
			},
			{
				"mediaType": "application/vnd.oci.image.manifest.v1+json",
				"digest":    subDigest,
				"platform":  map[string]string{"os": "linux", "architecture": "arm64"},
			},
		},
	})
	idxSum := sha256.Sum256(indexBytes)
	idxDigest := "sha256:" + hex.EncodeToString(idxSum[:])

	var registryURL string
	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "ghcr-ephemeral-token"})
			return
		}
		if r.Header.Get("Authorization") != "Bearer ghcr-ephemeral-token" {
			w.Header().Set("Www-Authenticate", `Bearer realm="`+registryURL+`/token",service="ghcr.io",scope="repository:nxiaok/quietdesk-server:pull"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/nxiaok/quietdesk-server/manifests/latest":
			w.Header().Set("Docker-Content-Digest", idxDigest)
			_, _ = w.Write(indexBytes)
		case "/v2/nxiaok/quietdesk-server/manifests/" + subDigest:
			w.Header().Set("Docker-Content-Digest", subDigest)
			_, _ = w.Write(subManifestBytes)
		case "/v2/nxiaok/quietdesk-server/blobs/" + cfgDigest:
			http.Redirect(w, r, cdn.URL+"/blob-payload", http.StatusTemporaryRedirect)
		default:
			http.NotFound(w, r)
		}
	}))
	defer reg.Close()
	registryURL = reg.URL

	httpClient := reg.Client()
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// Trust both TLS test servers by sharing transport with InsecureSkipVerify in test client only.
	httpClient.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify = true

	client := &RegistryClient{
		HTTPClient:  httpClient,
		RegistryURL: reg.URL,
	}
	info, err := client.CheckLatest(context.Background(), DefaultImageRepo, "latest")
	if err != nil {
		t.Fatalf("CheckLatest failed: %v", err)
	}
	if leakedAuthOnCDN {
		t.Fatal("Authorization header leaked across host redirect to CDN")
	}
	if info.Digest != idxDigest || info.Version != "0.8.0" || info.Revision != "deadbeef12345678" || info.CreatedAt == 0 {
		t.Fatalf("unexpected remote image metadata: %+v", info)
	}
}

type fakeContainer struct {
	ID      string
	Name    string
	Image   string
	Running bool
	Healthy string
	Env     []string
	Labels  map[string]string
}

func TestDaemonUpgradeAndAutoRollback(t *testing.T) {
	shortDir, err := os.MkdirTemp("/tmp", "qdupd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortDir) })

	sockPath := filepath.Join(shortDir, "docker.sock")
	ipcDir := filepath.Join(shortDir, "ipc")
	if err := os.MkdirAll(ipcDir, 0770); err != nil {
		t.Fatal(err)
	}

	oldDigest := "sha256:" + strings.Repeat("1", 64)
	goodDigest := "sha256:" + strings.Repeat("2", 64)
	badDigest := "sha256:" + strings.Repeat("3", 64)

	var (
		mu             sync.Mutex
		nextHealthMode = "healthy"
		containers     = map[string]*fakeContainer{
			"oldcontainer123456": {
				ID:      "oldcontainer123456",
				Name:    "/qda-quietdesk-server-1",
				Image:   DefaultImageRepo + ":latest",
				Running: true,
				Healthy: "healthy",
				Env:     []string{"QUIETDESK_SERVER_PUBLIC_URL=https://desk.example.com", "QUIETDESK_RUNNING_IMAGE_DIGEST=" + oldDigest},
				Labels: map[string]string{
					"com.docker.compose.project": "qda",
					"com.docker.compose.service": "quietdesk-server",
				},
			},
		}
		pulledImages = map[string]bool{
			DefaultImageRepo + ":latest": true,
		}
		seq int
	)

	listener, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.47"})
	})
	mux.HandleFunc("GET /v1.47/containers/json", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var out []containerSummary
		for _, c := range containers {
			state := "exited"
			if c.Running {
				state = "running"
			}
			out = append(out, containerSummary{
				ID:     c.ID,
				Names:  []string{c.Name},
				Image:  c.Image,
				State:  state,
				Labels: c.Labels,
			})
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /v1.47/containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := r.PathValue("id")
		c := findFake(containers, id)
		if c == nil {
			http.NotFound(w, r)
			return
		}
		state := "exited"
		if c.Running {
			state = "running"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Id":    c.ID,
			"Name":  c.Name,
			"Image": c.Image,
			"State": map[string]any{
				"Status":  state,
				"Running": c.Running,
				"Health":  map[string]string{"Status": c.Healthy},
			},
			"Config": map[string]any{
				"Image":  c.Image,
				"User":   "65532:65532",
				"Env":    c.Env,
				"Labels": c.Labels,
			},
			"HostConfig": map[string]any{"ReadonlyRootfs": true},
			"NetworkSettings": map[string]any{
				"Networks": map[string]any{
					"qda_default": map[string]any{
						"Aliases":   []string{"quietdesk-server", c.ID[:12]},
						"NetworkID": "net1",
					},
				},
			},
		})
	})
	mux.HandleFunc("POST /v1.47/images/create", func(w http.ResponseWriter, r *http.Request) {
		repo := r.URL.Query().Get("fromImage")
		tag := r.URL.Query().Get("tag")
		mu.Lock()
		pulledImages[repo+"@"+tag] = true
		mu.Unlock()
		_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
	})
	mux.HandleFunc("GET /v1.47/images/{ref}/json", func(w http.ResponseWriter, r *http.Request) {
		ref := r.PathValue("ref")
		mu.Lock()
		ok := pulledImages[ref]
		mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"RepoDigests": []string{ref}})
	})
	mux.HandleFunc("POST /v1.47/containers/create", func(w http.ResponseWriter, r *http.Request) {
		name := "/" + r.URL.Query().Get("name")
		var body struct {
			Image  string            `json:"Image"`
			Env    []string          `json:"Env"`
			Labels map[string]string `json:"Labels"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		defer mu.Unlock()
		for _, existing := range containers {
			if existing.Name == name {
				http.Error(w, "name conflict", http.StatusConflict)
				return
			}
		}
		seq++
		newID := "newcontainer00000" + string(rune('0'+seq))
		containers[newID] = &fakeContainer{
			ID:      newID,
			Name:    name,
			Image:   body.Image,
			Running: false,
			Healthy: nextHealthMode,
			Env:     body.Env,
			Labels:  body.Labels,
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": newID})
	})
	mux.HandleFunc("POST /v1.47/containers/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if c := findFake(containers, r.PathValue("id")); c != nil {
			c.Running = false
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /v1.47/containers/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if c := findFake(containers, r.PathValue("id")); c != nil {
			c.Running = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /v1.47/containers/{id}/rename", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if c := findFake(containers, r.PathValue("id")); c != nil {
			c.Name = "/" + r.URL.Query().Get("name")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("DELETE /v1.47/containers/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		c := findFake(containers, r.PathValue("id"))
		if c == nil {
			http.NotFound(w, r)
			return
		}
		delete(containers, c.ID)
		w.WriteHeader(http.StatusNoContent)
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(listener) }()
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- RunDaemon(ctx, DaemonConfig{
			SocketPath:     sockPath,
			IPCDir:         ipcDir,
			AllowedRepo:    DefaultImageRepo,
			ComposeProject: "qda",
			PollInterval:   50 * time.Millisecond,
			PreStopDelay:   20 * time.Millisecond,
			VerifyTimeout:  3 * time.Second,
		})
	}()

	waitForStatus := func(pred func(DaemonStatus) bool) DaemonStatus {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var st DaemonStatus
			if ReadJSON(ipcDir, StatusFile, &st) == nil && pred(st) {
				return st
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("timed out waiting for daemon status")
		return DaemonStatus{}
	}

	initial := waitForStatus(func(st DaemonStatus) bool {
		return st.IsOnline(time.Now()) && st.RunningDigest == oldDigest
	})
	if initial.ContainerName != "qda-quietdesk-server-1" {
		t.Fatalf("unexpected container name: %+v", initial)
	}

	// 1. Successful upgrade to goodDigest
	mgr := &Manager{
		Version:   "0.7.3",
		IPCDir:    ipcDir,
		ImageRepo: DefaultImageRepo,
		ImageTag:  "latest",
	}
	mgr.cached = RemoteImage{Repository: DefaultImageRepo, Tag: "latest", Digest: goodDigest, Version: "0.7.4"}
	mgr.hasCached = true

	req, err := mgr.Trigger("root-admin", goodDigest)
	if err != nil {
		t.Fatalf("Trigger failed: %v", err)
	}
	upgraded := waitForStatus(func(st DaemonStatus) bool {
		return st.RequestID == req.ID && st.State == StateIdle && st.LastResult == ResultSucceeded
	})
	if upgraded.RunningDigest != goodDigest {
		t.Fatalf("expected running digest %s, got %+v", goodDigest, upgraded)
	}

	// 2. Unhealthy replacement triggers automatic rollback to goodDigest container!
	mu.Lock()
	nextHealthMode = "unhealthy"
	mu.Unlock()
	mgr.cached = RemoteImage{Repository: DefaultImageRepo, Tag: "latest", Digest: badDigest, Version: "0.7.5"}
	req2, err := mgr.Trigger("root-admin", badDigest)
	if err != nil {
		t.Fatalf("second Trigger failed: %v", err)
	}
	rolledBack := waitForStatus(func(st DaemonStatus) bool {
		return st.RequestID == req2.ID && st.State == StateIdle && st.LastResult == ResultRolledBack
	})
	if rolledBack.RunningDigest != goodDigest {
		t.Fatalf("expected rollback to preserve %s, got %+v", goodDigest, rolledBack)
	}

	// 3. Disallowed repository is rejected without pulling or stopping container.
	badRepoReq := UpgradeRequest{
		ID:          "evil01",
		RequestedAt: time.Now().Unix(),
		Actor:       "attacker",
		ImageRepo:   "ghcr.io/attacker/evil",
		Digest:      badDigest,
	}
	if err := WriteAtomicJSON(ipcDir, RequestFile, badRepoReq); err != nil {
		t.Fatal(err)
	}
	rejected := waitForStatus(func(st DaemonStatus) bool {
		return st.RequestID == "evil01" && st.State == StateIdle && st.LastResult == ResultFailed
	})
	if !strings.Contains(rejected.Message, "不在允许范围内") {
		t.Fatalf("expected allowlist rejection message, got %q", rejected.Message)
	}
	if errors.Is(context.Canceled, nil) {
		t.Fatal("unreachable")
	}
	cancel()
	<-done
}

func findFake(all map[string]*fakeContainer, idOrName string) *fakeContainer {
	if c, ok := all[idOrName]; ok {
		return c
	}
	withSlash := "/" + strings.TrimPrefix(idOrName, "/")
	for _, c := range all {
		if c.Name == withSlash {
			return c
		}
	}
	return nil
}
