// Package backup implements the managed macOS local POSIX tar connector.
package backup

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
	"quietdesk/account/wire"
)

const marker = ".quietdesk-backup-target"

var (
	ErrOffline = errors.New("selected local backup target is unavailable")
	ErrExpired = errors.New("snapshot has expired")
)

type Request struct {
	Action, Target, Store, Source, Snapshot, File, Destination string
	Machine, StateDir                                          string
	Version                                                    int64
}

type Authorize func(context.Context, wire.ManagedBackupRequest) (wire.ManagedBackupGrant, error)

type Result struct {
	Snapshot string `json:"snapshot"`
	Path     string `json:"path"`
}

func newID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0xf | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func InitTarget(dir, id, stateDir string) error {
	if !wire.ValidUUID(id) {
		return errors.New("invalid target ID")
	}
	dir, err := checkedPath(dir, stateDir)
	if err != nil {
		return err
	}
	root, err := privateStore(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil || len(entries) != 0 {
		return errors.New("backup target must be a dedicated empty private folder")
	}
	f, err := root.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, id)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		err = errors.Join(err, root.Remove(marker))
	}
	return err
}

func Run(ctx context.Context, req Request, authorize Authorize) (result Result, err error) {
	if !wire.ValidUUID(req.Target) || !wire.ValidDeviceUUID(req.Machine) {
		return result, errors.New("invalid target or machine ID")
	}
	action := wire.ManagedBackupRequest{Action: req.Action, Target: req.Target, Version: req.Version,
		Operation: newID(), Snapshot: req.Snapshot, Stage: "start"}
	switch req.Action {
	case "backup":
		action.Snapshot = newID()
	case "restore":
		if !filepath.IsAbs(req.Destination) || filepath.Clean(req.Destination) != req.Destination || req.Destination == "/" {
			return result, errors.New("provide a clean absolute path for a new file")
		}
		if !wire.ValidUUID(req.Snapshot) || !fs.ValidPath(req.File) || req.File == "." {
			return result, errors.New("provide a snapshot ID and one relative file path")
		}
	default:
		return result, errors.New("unknown backup action")
	}
	grant, err := authorize(ctx, action)
	if err != nil {
		return result, err
	}
	defer func() {
		action.Stage = "failed"
		if err == nil {
			action.Stage = "succeeded"
		}
		if _, auditErr := authorize(context.WithoutCancel(ctx), action); auditErr != nil {
			err = errors.Join(err, fmt.Errorf("could not record %s result in organization audit: %w", action.Stage, auditErr))
		}
	}()

	storePath, err := checkedPath(req.Store, req.StateDir)
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	store, err := openTarget(storePath, req.Target)
	if err != nil {
		return result, err
	}
	defer store.Close()
	original, err := store.Stat(".")
	if err != nil {
		return result, err
	}
	namespace := filepath.Join(grant.Organization, req.Machine)
	if !wire.ValidUUID(grant.Organization) {
		return result, errors.New("invalid tenant grant")
	}
	dir, err := openNamespace(store, grant.Organization, req.Machine, req.Action == "backup")
	if err != nil {
		return result, err
	}
	defer dir.Close()
	publish := func(expiresAt int64) error {
		current, err := openTarget(storePath, req.Target)
		if err != nil {
			return err
		}
		defer current.Close()
		info, err := current.Stat(".")
		if err != nil || !os.SameFile(info, original) {
			return ErrOffline
		}
		action.Stage, action.ExpiresAt = "publish", expiresAt
		fresh, err := authorize(ctx, action)
		if err != nil {
			return err
		}
		if fresh.Organization != grant.Organization {
			return errors.New("managed tenant changed during operation")
		}
		if fresh.Now >= expiresAt {
			return ErrExpired
		}
		return ctx.Err()
	}
	if req.Action == "backup" {
		source, err := checkedPath(req.Source, req.StateDir, storePath)
		if err != nil {
			return result, err
		}
		err = writeSnapshot(ctx, dir, action.Snapshot, source, grant.ExpiresAt, publish)
		if err != nil {
			return result, err
		}
		return Result{Snapshot: action.Snapshot, Path: filepath.Join(storePath, namespace, action.Snapshot)}, nil
	}
	parent, err := checkedPath(filepath.Dir(req.Destination))
	if err != nil {
		return result, err
	}
	for _, protected := range []string{req.StateDir, storePath} {
		inside, err := withinDirectory(parent, protected)
		if err != nil {
			return result, err
		}
		if inside {
			return result, errors.New("restore location is inside protected state or the backup target")
		}
	}
	destination := filepath.Join(parent, filepath.Base(req.Destination))
	if err := restore(ctx, dir, req.Snapshot, req.File, destination, grant.Now, publish); err != nil {
		return result, err
	}
	return Result{Snapshot: req.Snapshot, Path: destination}, nil
}

func checkedPath(path string, excluded ...string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("provide a clean absolute path")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	for _, other := range excluded {
		other, err = filepath.EvalSymlinks(other)
		if err != nil {
			return "", err
		}
		overlap, err := overlaps(path, other)
		if err != nil {
			return "", err
		}
		if overlap {
			return "", errors.New("selected folders overlap protected state or the backup target")
		}
	}
	return path, nil
}

// Compare directory identities so alternate mount paths and case variants
// cannot select protected state or the target itself.
func overlaps(left, right string) (bool, error) {
	found, err := withinDirectory(left, right)
	if err != nil || found {
		return found, err
	}
	return withinDirectory(right, left)
}

func withinDirectory(path, ancestor string) (bool, error) {
	want, err := os.Stat(ancestor)
	if err != nil {
		return false, err
	}
	for {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		if os.SameFile(info, want) {
			return true, nil
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false, nil
		}
		path = parent
	}
}

func openNamespace(store *os.Root, org, machine string, create bool) (*os.Root, error) {
	open := func(root *os.Root, name string) (*os.Root, error) {
		if create {
			if err := root.Mkdir(name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
				return nil, err
			}
		}
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return nil, errors.New("invalid private backup namespace")
		}
		return root.OpenRoot(name)
	}
	tenant, err := open(store, org)
	if err != nil {
		return nil, err
	}
	defer tenant.Close()
	return open(tenant, machine)
}

func openLocalDir(dir string) (*os.File, error) {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), dir)
	var stat unix.Statfs_t
	var object unix.Stat_t
	if unix.Fstatfs(fd, &stat) != nil || stat.Flags&unix.MNT_LOCAL == 0 ||
		unix.Fstat(fd, &object) != nil || object.Flags&unix.SF_DATALESS != 0 {
		f.Close()
		return nil, errors.New("selected folder requires a local filesystem")
	}
	return f, nil
}

func privateStore(path string) (*os.Root, error) {
	f, err := openLocalDir(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	opened, readErr := f.Stat()
	info, err := root.Stat(".")
	if readErr != nil || err != nil || !os.SameFile(info, opened) || info.Mode().Perm() != 0700 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		root.Close()
		return nil, errors.New("backup target requires a private directory owned by the operator")
	}
	return root, nil
}

func openTarget(path, id string) (*os.Root, error) {
	root, err := privateStore(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	info, err := root.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(id)) {
		root.Close()
		return nil, ErrOffline
	}
	data, err := root.ReadFile(marker)
	if err != nil || string(data) != id {
		root.Close()
		return nil, ErrOffline
	}
	return root, nil
}
