// QuietDesk's administrator provisioning tool and launchd heartbeat process.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"quietdesk/account/kernel"
	"quietdesk/account/wire"
)

const stateDirectory = "/Library/Application Support/QuietDesk Managed"

type enrollment struct {
	Identity   kernel.MachineIdentity
	StorageKey []byte
	Version    int64
}

func main() {
	if os.Geteuid() != 0 {
		log.Fatal("administrator authorization is required")
	}
	args := os.Args[1:]
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	if len(args) != 0 {
		if err := execute(ctx, stateDirectory, args, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := execute(ctx, stateDirectory, []string{"heartbeat"}, io.Discard); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Print("machine heartbeat unavailable: ", err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
}

func execute(ctx context.Context, dir string, args []string, output io.Writer) error {
	if args[0] == "provision" {
		if len(args) != 3 && len(args) != 4 {
			return errors.New("provide HTTPS origin, personal device UUID and optional certificate fingerprint")
		}
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return errors.New("machine state requires a private administrator-owned directory")
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	path := filepath.Join(dir, "enrollment.json")
	if args[0] == "provision" {
		return provision(ctx, path, args, output)
	}
	if args[0] == "remove" {
		// The owner revokes the binding independently; without a fresh report its lease expires.
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	defer clear(data)
	var state enrollment
	if err := json.Unmarshal(data, &state); err != nil {
		return errors.New("cannot read machine enrollment")
	}
	defer clear(state.Identity.Seed)
	defer clear(state.StorageKey)
	request := wire.ManagedMachineRuntimeRequest{Version: state.Version}
	switch args[0] {
	case "prove":
		if len(args) != 2 {
			return errors.New("provide the reservation version")
		}
		request.Version, err = strconv.ParseInt(args[1], 10, 64)
		if err != nil || request.Version <= 0 {
			return errors.New("invalid reservation version")
		}
	case "heartbeat":
		if state.Version == 0 {
			return nil
		}
		request.Role = wire.MachineAgent
	default:
		return errors.New("unknown managed machine command")
	}
	k, err := openKernel(dir, state.StorageKey)
	if err != nil {
		return err
	}
	defer k.Close()
	status, err := k.ReportMachine(ctx, state.Identity, request)
	if err != nil {
		return kernel.PublicError(err)
	}
	if request.Role == wire.MachineAgent {
		return nil
	}
	state.Version = status.Version
	if err := save(path, state); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(status)
}

func provision(ctx context.Context, path string, args []string, output io.Writer) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return errors.New("remove the previous enrollment before provisioning a new identity")
	}
	id, err := kernel.NewMachineIdentity()
	if err != nil {
		return err
	}
	defer clear(id.Seed)
	reservation, err := id.Reservation(args[2])
	if err != nil {
		return kernel.PublicError(err)
	}
	key := make([]byte, 32)
	defer clear(key)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	// A fresh enrollment starts with a fresh account kernel store and trust configuration.
	if err := os.Remove(filepath.Join(dir, "kernel.state")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	k, err := openKernel(dir, key)
	if err != nil {
		return err
	}
	defer k.Close()
	pin := ""
	if len(args) == 4 {
		pin = args[3]
	}
	probe, err := k.SetServer(ctx, args[1], pin)
	if err != nil {
		return kernel.PublicError(err)
	}
	if probe.NeedsPin {
		return fmt.Errorf("verify the server certificate independently before supplying SHA-256 pin %s", probe.Fingerprint)
	}
	if err := save(path, enrollment{Identity: id, StorageKey: key}); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(reservation)
}

func openKernel(dir string, key []byte) (*kernel.Kernel, error) {
	return kernel.Open(kernel.Options{StateDir: dir, StorageKey: key,
		Device: kernel.DeviceMetadata{Name: "QuietDesk", Platform: "macos"}})
}

func save(path string, state enrollment) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".enrollment-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(state)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
