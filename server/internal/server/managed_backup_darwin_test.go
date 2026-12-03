package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/managed/backup"
	"quietdesk/account/wire"
	"quietdesk/server/internal/devices"
)

func TestManagedBackupLocalEndToEnd(t *testing.T) {
	base := t.TempDir()
	policyPath := filepath.Join(base, "policy.json")
	f := newFixtureWithOptions(t, true, func(_ *fixture, options *Options) { options.BackupPolicyFile = policyPath })
	f.now.Store(time.Now().Unix())
	_, owner := organizationFixtureAccount(t, f, "backup-local", "user")
	org := organizationCreate(t, owner, "Local fixture")
	machine := f.device()
	version := bindBackupMachine(t, owner, machine, org)
	credential := kernel.MachineIdentity{UUID: machine.Device.UUID, Seed: machine.Key.Seed()}
	dir := func(name string) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	target := "10000000-0000-4000-8000-000000000001"
	policy := []devices.BackupPolicy{{Organization: org, Machine: credential.UUID, Target: target, Until: f.now.Load() + 3600, Retention: 3600}}
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policyPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	req := backup.Request{Action: "backup", Target: target, Store: dir("provider"), Source: dir("source"),
		StateDir: dir("machine"), Machine: credential.UUID, Version: version}
	recovery := dir("recovery")
	kernelKey := make([]byte, 32)
	rand.Read(kernelKey)
	k, err := kernel.Open(kernel.Options{StateDir: req.StateDir, StorageKey: kernelKey,
		Device: kernel.DeviceMetadata{Name: "Local test", Platform: "macos"}})
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	pin := sha256.Sum256(f.test.Certificate().Raw)
	if _, err := k.SetServer(t.Context(), f.test.URL, fmt.Sprintf("%x", pin)); err != nil {
		t.Fatal(err)
	}
	if err := backup.InitTarget(req.Store, target, req.StateDir); err != nil {
		t.Fatal(err)
	}
	// The local connector uses the enrolled machine and the real signed account API.
	authorize := func(ctx context.Context, request wire.ManagedBackupRequest) (wire.ManagedBackupGrant, error) {
		return k.AuthorizeManagedBackup(ctx, credential, request)
	}
	payload := []byte("synthetic local TLS backup and restore")
	original := filepath.Join(req.Source, "sample.txt")
	if err := os.WriteFile(original, payload, 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := backup.Run(t.Context(), req, authorize)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	req.Action, req.Snapshot, req.File = "restore", snapshot.Snapshot, "sample.txt"
	req.Destination = filepath.Join(recovery, "sample-restored.txt")
	if _, err := backup.Run(t.Context(), req, authorize); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(req.Destination)
	if err != nil || sha256.Sum256(got) != sha256.Sum256(payload) {
		t.Fatalf("restore SHA-256 mismatch: %x, %v", sha256.Sum256(got), err)
	}
	t.Logf("loopback TLS and local tar restore SHA-256 %x", sha256.Sum256(got))
	var successes int
	err = f.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit WHERE organization_id=? AND actor_id=?
		AND action IN ('organization.backup.backup.succeeded', 'organization.backup.restore.succeeded')`,
		org, credential.UUID).Scan(&successes)
	if err != nil || successes != 2 {
		t.Fatalf("expected both audited outcomes, got %d: %v", successes, err)
	}
}
