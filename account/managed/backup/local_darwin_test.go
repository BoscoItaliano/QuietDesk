package backup

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"quietdesk/account/wire"
)

func TestLocalSnapshotRestore(t *testing.T) {
	base := t.TempDir()
	dir := func(name string) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	req := Request{Action: "backup", Source: dir("source"), Store: dir("sandbox"), StateDir: dir("state"),
		Machine: newID(), Target: newID(), Version: 1}
	out := dir("restore")
	if err := InitTarget(req.Store, req.Target, req.StateDir); err != nil {
		t.Fatal(err)
	}
	payload := []byte("RWP-86 synthetic example\x00\xff")
	path := filepath.Join(req.Source, "example.dat")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	org, other := newID(), newID()
	grantAt := func(org string, now int64, beforePublish error) Authorize {
		return func(_ context.Context, request wire.ManagedBackupRequest) (wire.ManagedBackupGrant, error) {
			if request.Stage == "publish" && beforePublish != nil {
				return wire.ManagedBackupGrant{}, beforePublish
			}
			return wire.ManagedBackupGrant{Organization: org, Now: now, ExpiresAt: now + 60}, nil
		}
	}
	authorized := grantAt(org, 100, nil)
	rejected := errors.New("connector authorization revoked")
	if _, err := Run(t.Context(), req, grantAt(org, 100, rejected)); !errors.Is(err, rejected) {
		t.Fatalf("expected authorization failure before publication: %v", err)
	}
	ns := filepath.Join(req.Store, org, req.Machine)
	if items, err := os.ReadDir(ns); err != nil || len(items) != 0 {
		t.Fatalf("failed backup left staging or visible snapshot: %v, %v", items, err)
	}
	result, err := Run(t.Context(), req, authorized)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	req.Action, req.Snapshot, req.File = "restore", result.Snapshot, "example.dat"
	req.Destination = filepath.Join(out, "recovered.dat")
	for _, scenario := range []struct {
		name string
		auth Authorize
		want error
	}{
		{"other tenant", grantAt(other, 100, nil), os.ErrNotExist},
		{"expired", grantAt(org, 160, nil), ErrExpired},
		{"revoked before publication", grantAt(org, 100, rejected), rejected},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if _, err := Run(t.Context(), req, scenario.auth); !errors.Is(err, scenario.want) {
				t.Fatalf("unexpected failure: %v", err)
			}
			if items, err := os.ReadDir(out); err != nil || len(items) != 0 {
				t.Fatalf("failed restore left files: %v, %v", items, err)
			}
		})
	}
	original := req
	original.Destination = path
	if _, err := Run(t.Context(), original, authorized); err == nil {
		t.Fatal("restore accepted the original source folder")
	}
	offline := req
	offline.Store = filepath.Join(base, "disconnected")
	if _, err := Run(t.Context(), offline, authorized); !errors.Is(err, ErrOffline) {
		t.Fatalf("unexpected offline error: %v", err)
	}

	errs := make(chan error, 2)
	var runners sync.WaitGroup
	for range 2 {
		runners.Go(func() {
			_, err := Run(t.Context(), req, authorized)
			errs <- err
		})
	}
	runners.Wait()
	close(errs)
	var successes, collisions int
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, os.ErrExist):
			collisions++
		default:
			t.Fatal(err)
		}
	}
	actual, err := os.ReadFile(req.Destination)
	if err != nil || successes != 1 || collisions != 1 || sha256.Sum256(actual) != sha256.Sum256(payload) {
		t.Fatalf("recovery mismatch: SHA-256 %x, winners %d, collisions %d, error %v", sha256.Sum256(actual), successes, collisions, err)
	}
	t.Logf("deleted synthetic file restored to a new path with matching SHA-256 %x", sha256.Sum256(actual))
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("original path was modified: %v", err)
	}
	if items, err := os.ReadDir(out); err != nil || len(items) != 1 {
		t.Fatalf("unexpected restore staging: %v, %v", items, err)
	}

	sibling := req
	sibling.Destination = filepath.Join(base, "sibling.txt")
	if _, err := Run(t.Context(), sibling, authorized); err != nil {
		t.Fatalf("restore to a sibling of the original source folder: %v", err)
	}

	f, err := os.OpenFile(filepath.Join(result.Path, "files.tar"), os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte{0xeb}, 512)
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	req.Destination = filepath.Join(out, "corrupt.dat")
	if _, err := Run(t.Context(), req, authorized); err == nil {
		t.Fatal("corrupt archive restored")
	}
	if _, err := os.Stat(req.Destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt archive left a destination: %v", err)
	}
}
