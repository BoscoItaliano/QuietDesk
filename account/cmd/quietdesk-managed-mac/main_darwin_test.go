package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/managed"
	"quietdesk/account/managed/backup"
	"quietdesk/account/wire"
)

func TestEnrollmentProofAndHeartbeatUseOnlyMachineIdentity(t *testing.T) {
	serverKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const personalDevice = "f3ad9393-b66b-49d9-8146-db541474e6e8"
	var reservation wire.ManagedMachineOwnerRequest
	requests := make(chan wire.ManagedMachineRuntimeRequest, 5)
	var grantHealth atomic.Bool
	deployments := make(chan wire.MachineEnrollmentRequest, 1)
	var backupRequests atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case wire.APIPrefix + "/server/info":
			json.NewEncoder(w).Encode(wire.ServerInfo{
				ServerID: "3c05c947af634ccb8c5ea2dae7549756", Name: "Fixture", Version: "0.1.0",
				Time: time.Now().Unix(), Registration: wire.RegistrationClosed, WebURL: "https://" + r.Host,
				Features: wire.ServerFeatures{ManagedMachines: true},
				CertKeys: []wire.SigningKey{{KID: "c1", Pub: wire.EncodeB64U(serverKey)}},
				Policy:   wire.ServerPolicy{CertTTL: 86400, PresenceInterval: 30},
			})
		case wire.APIPrefix + wire.ManagedMachineEnrollmentPath:
			body, _ := io.ReadAll(r.Body)
			key, _ := reservation.PublicKey()
			headers, err := wire.ReadRequestHeaders(r.Header)
			if err != nil || headers.Device != reservation.ID ||
				wire.VerifyRequest(r.Method, r.RequestURI, body, headers, key, time.Now()) != nil {
				t.Error("deployment was not signed by the machine key")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var request wire.MachineEnrollmentRequest
			if json.Unmarshal(body, &request) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			deployments <- request
			json.NewEncoder(w).Encode(wire.MachineEnrollmentReceipt{InviteID: request.InviteID,
				OrganizationID: request.OrganizationID, GroupID: request.GroupID, MachineID: request.MachineID,
				MachineVersion: request.MachineVersion, InstallVersion: request.InstallVersion, EnrolledAt: time.Now().Unix()})
		case wire.APIPrefix + wire.ManagedBackupPath:
			body, _ := io.ReadAll(r.Body)
			key, _ := reservation.PublicKey()
			headers, err := wire.ReadRequestHeaders(r.Header)
			if err != nil || headers.Device != reservation.ID ||
				wire.VerifyRequest(r.Method, r.RequestURI, body, headers, key, time.Now()) != nil {
				t.Error("backup request failed machine signature verification")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			backupRequests.Add(1)
			now := time.Now().Unix()
			json.NewEncoder(w).Encode(wire.ManagedBackupGrant{Organization: "80013d94-7891-4b70-bc85-dfc4327d9dab", Now: now, ExpiresAt: now + 3600})
		case wire.APIPrefix + wire.ManagedMachineRuntimePath:
			body, _ := io.ReadAll(r.Body)
			key, _ := reservation.PublicKey()
			headers, err := wire.ReadRequestHeaders(r.Header)
			if err != nil || headers.Device != reservation.ID ||
				wire.VerifyRequest(r.Method, r.RequestURI, body, headers, key, time.Now()) != nil {
				t.Error("runtime request failed verification with the exported public key")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var request wire.ManagedMachineRuntimeRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			requests <- request
			state := wire.MachineProved
			if request.Role == wire.MachineAgent {
				state = wire.MachineBound
			}
			reply := wire.ManagedMachineStatus{
				ManagedMachinePresence: wire.ManagedMachinePresence{ID: reservation.ID, Version: request.Version},
				State:                  state,
			}
			if grantHealth.Load() && request.HealthCapable && request.Health == nil {
				reply.HealthGrant = &wire.ManagedHealthGrant{Epoch: "synthetic-epoch"}
			}
			json.NewEncoder(w).Encode(reply)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cert := sha256.Sum256(server.Certificate().Raw)
	dir := filepath.Join(t.TempDir(), "state")
	var output bytes.Buffer
	run := func(args ...string) {
		t.Helper()
		if err := execute(t.Context(), dir, args, &output); err != nil {
			t.Fatal(err)
		}
	}
	run("provision", server.URL, personalDevice, hex.EncodeToString(cert[:]))
	var publicFields map[string]json.RawMessage
	if err := json.Unmarshal(output.Bytes(), &publicFields); err != nil || len(publicFields) != 4 {
		t.Fatal("reservation must export only action, UUIDs and public key", err)
	}
	if err := json.Unmarshal(output.Bytes(), &reservation); err != nil {
		t.Fatal(err)
	}
	file, err := os.Stat(filepath.Join(dir, "enrollment.json"))
	if err != nil || file.Mode().Perm() != 0600 {
		t.Fatal("credential must have owner-only file access", err)
	}
	run("heartbeat")
	if len(requests) != 0 {
		t.Fatal("heartbeat before proof")
	}
	run("prove", "1")
	code, err := wire.GenerateEnrollmentToken()
	if err != nil {
		t.Fatal(err)
	}
	deployment := wire.MachineEnrollmentRequest{MachineID: reservation.ID, MachineVersion: 1, Code: code,
		InstallVersion: "0.7.69.129", InviteID: "25c33f80-3775-4766-8fe9-cac45cbebacc",
		OrganizationID: "80013d94-7891-4b70-bc85-dfc4327d9dab", GroupID: "bd3fc6f0-3f0e-404f-8aad-d89bacc317af"}
	if err := managed.Write(filepath.Join(dir, managed.DeploymentFile), deployment); err != nil {
		t.Fatal(err)
	}
	run("heartbeat")
	if len(deployments) != 1 || <-deployments != deployment {
		t.Fatal("helper did not submit the staged machine deployment")
	}
	output.Reset()
	run("deployment-status")
	var result managed.DeploymentResult
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.Receipt == nil ||
		result.Receipt.InviteID != deployment.InviteID || bytes.Contains(output.Bytes(), []byte(code)) {
		t.Fatal("missing or unsafe local enrollment receipt")
	}
	if len(requests) != 2 {
		t.Fatalf("expected signed proof and heartbeat, got %d reports", len(requests))
	}
	proof, beat := <-requests, <-requests
	if proof != (wire.ManagedMachineRuntimeRequest{Version: 1}) ||
		beat != (wire.ManagedMachineRuntimeRequest{Version: 1, Role: wire.MachineAgent, HealthCapable: true}) {
		t.Fatal("unexpected managed runtime roles")
	}
	grantHealth.Store(true)
	run("heartbeat")
	if len(requests) != 2 {
		t.Fatalf("expected an authorization heartbeat and signed sample, got %d requests", len(requests))
	}
	poll, report := <-requests, <-requests
	if poll.Health != nil || report.Health == nil || report.Health.Epoch != "synthetic-epoch" ||
		report.Health.Inventory == nil || report.Health.Inventory.Platform != "darwin" ||
		report.Health.DiskFree == nil || report.Health.CollectedAt <= 0 {
		t.Fatalf("unexpected health upload to isolated endpoint: %+v", report.Health)
	}
	local := t.TempDir()
	src, target, dest := filepath.Join(local, "source"), filepath.Join(local, "target"), filepath.Join(local, "restore")
	for _, folder := range []string{src, target, dest} {
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const targetID = "27cbc61b-673b-49d8-af8f-74358b6b4500"
	if err := os.WriteFile(filepath.Join(src, "synthetic.txt"), []byte("backup fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	run("backup-target-init", targetID, target)
	output.Reset()
	run("backup", targetID, target, src)
	var snapshot backup.Result
	if err := json.Unmarshal(output.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	var state enrollment
	if err := managed.Read(filepath.Join(dir, "enrollment.json"), &state); err != nil {
		t.Fatal(err)
	}
	denied := errors.New("operator declined")
	calls := backupRequests.Load()
	restored := filepath.Join(dest, "new.txt")
	args := []string{"restore", targetID, target, snapshot.Snapshot, "synthetic.txt", restored}
	if err := runBackup(t.Context(), dir, state, args, io.Discard, func(req backup.Request) error {
		if filepath.Base(req.Destination) != "new.txt" || req.File != "synthetic.txt" {
			t.Fatal("confirmation did not receive the selected file and destination")
		}
		return denied
	}); !errors.Is(err, denied) || backupRequests.Load() != calls {
		t.Fatalf("declined restore reached the provider or authorization API: %v", err)
	}
	if err := runBackup(t.Context(), dir, state, args, io.Discard, func(backup.Request) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(restored); err != nil || string(data) != "backup fixture" {
		t.Fatalf("restore did not write the confirmed new path: %v", err)
	}
	run("remove")
	run("remove")
	if err := execute(t.Context(), dir, []string{"heartbeat"}, io.Discard); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("heartbeat after removal returned %v", err)
	}
}

func TestWakeBindingRevalidatesLocalInterface(t *testing.T) {
	iface := &net.Interface{Name: "fixture", Flags: net.FlagUp | net.FlagBroadcast, HardwareAddr: net.HardwareAddr{2, 0, 0, 0, 0, 1}}
	ip := func(last byte) net.Addr {
		return &net.IPNet{IP: net.IPv4(192, 0, 2, last), Mask: net.CIDRMask(24, 32)}
	}
	initial, err := validatedWakeBinding("site", iface, []net.Addr{ip(2)})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := validatedWakeBinding("site", iface, []net.Addr{ip(3)})
	if err != nil || changed == initial {
		t.Fatalf("changed IPv4 retained the provisioned binding: %v, %v", changed, err)
	}
	if _, err := validatedWakeBinding("site", iface, []net.Addr{ip(2), ip(3)}); err == nil {
		t.Fatal("ambiguous IPv4 source accepted")
	}
	iface.Flags = net.FlagBroadcast
	if _, err := validatedWakeBinding("site", iface, []net.Addr{ip(2)}); err == nil {
		t.Fatal("inactive interface accepted")
	}
}
