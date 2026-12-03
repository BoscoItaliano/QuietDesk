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
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"quietdesk/account/kernel"
	"quietdesk/account/managed"
	"quietdesk/account/managed/backup"
	"quietdesk/account/wire"
)

const stateDirectory = "/Library/Application Support/QuietDesk Managed"

type enrollment struct {
	Identity   kernel.MachineIdentity
	StorageKey []byte
	Version    int64
	Wake       *wakeBinding `json:",omitempty"`
}

type wakeBinding struct {
	Site      string
	Interface string
	Hardware  string
	Address   string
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
	if args[0] == "backup-target-init" {
		if len(args) != 3 {
			return errors.New("usage: backup-target-init TARGET_UUID EMPTY_PRIVATE_TARGET_FOLDER")
		}
		return backup.InitTarget(args[2], args[1], dir)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	if args[0] == "deployment-status" && len(args) == 1 {
		var result managed.DeploymentResult
		if err := managed.Read(filepath.Join(dir, managed.DeploymentResultFile), &result); err != nil {
			return errors.New("no local deployment result available")
		}
		return json.NewEncoder(output).Encode(result)
	}
	path := filepath.Join(dir, "enrollment.json")
	if args[0] == "provision" {
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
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
	switch args[0] {
	case "wake-enable":
		if len(args) != 3 || !wire.ValidDeviceUUID(args[1]) || state.Version <= 0 {
			return errors.New("provide the assigned site UUID and local LAN interface after proving enrollment")
		}
		binding, err := localWakeBinding(args[1], args[2])
		if err != nil {
			return err
		}
		state.Wake = &binding
		return save(path, state)
	case "wake-disable":
		if len(args) != 1 {
			return errors.New("wake-disable takes no arguments")
		}
		state.Wake = nil
		return save(path, state)
	}
	if args[0] == "backup" || args[0] == "restore" {
		if err := unix.Flock(int(lock.Fd()), unix.LOCK_UN); err != nil {
			return err
		}
		return runBackup(ctx, dir, state, args, output, confirmRestore)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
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
		request.HealthCapable = true
	default:
		return errors.New("unknown managed machine command")
	}
	k, err := openKernel(dir, state.StorageKey)
	if err != nil {
		return err
	}
	defer k.Close()
	if request.Role == wire.MachineAgent {
		if err := managed.ProcessDeployment(dir, dir, state.Identity.UUID, state.Version,
			func(req wire.MachineEnrollmentRequest) (wire.MachineEnrollmentReceipt, error) {
				return k.EnrollMachine(ctx, state.Identity, req)
			}); err != nil {
			return err
		}
	}
	status, err := k.ReportMachine(ctx, state.Identity, request)
	if err != nil {
		return kernel.PublicError(err)
	}
	if request.Role == wire.MachineAgent {
		if status.HealthGrant != nil {
			request.Health = managed.CollectHealth(dir, *status.HealthGrant)
			if request.Health != nil {
				if _, err := k.ReportMachine(ctx, state.Identity, request); err != nil {
					log.Print("managed health report unavailable")
				}
			}
		}
		if state.Wake != nil && status.State == wire.MachineBound {
			binding, err := localWakeBinding(state.Wake.Site, state.Wake.Interface)
			if err != nil || binding != *state.Wake {
				log.Print("wake relay paused: verify the local LAN interface and renew the binding")
				return nil
			}
			if _, err := k.RelayWake(ctx, state.Identity, state.Version, binding.Site, binding.Interface); err != nil {
				log.Print("wake relay unavailable: ", kernel.PublicError(err))
			}
		}
		return nil
	}
	state.Version = status.Version
	if err := save(path, state); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(status)
}

func localWakeBinding(site, interfaceName string) (wakeBinding, error) {
	iface, err := net.InterfaceByName(interfaceName)
	if err != nil {
		return wakeBinding{}, errors.New("wake relay LAN interface is unavailable")
	}
	addresses, err := iface.Addrs()
	if err != nil {
		return wakeBinding{}, err
	}
	return validatedWakeBinding(site, iface, addresses)
}

func validatedWakeBinding(site string, iface *net.Interface, addresses []net.Addr) (wakeBinding, error) {
	if iface.Flags&(net.FlagUp|net.FlagBroadcast) != net.FlagUp|net.FlagBroadcast ||
		iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || len(iface.HardwareAddr) != 6 {
		return wakeBinding{}, errors.New("wake relay requires an active broadcast LAN interface")
	}
	var address string
	for _, candidate := range addresses {
		ipnet, ok := candidate.(*net.IPNet)
		if !ok {
			continue
		}
		prefix, bits := ipnet.Mask.Size()
		ip := ipnet.IP.To4()
		if ip == nil || !ip.IsGlobalUnicast() || bits != 32 || prefix < 1 || prefix > 30 {
			continue
		}
		if address != "" {
			return wakeBinding{}, errors.New("wake relay requires a single LAN IPv4 address")
		}
		address = ipnet.String()
	}
	if address == "" {
		return wakeBinding{}, errors.New("wake relay LAN interface has no usable IPv4 address")
	}
	return wakeBinding{Site: site, Interface: iface.Name, Hardware: iface.HardwareAddr.String(), Address: address}, nil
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
