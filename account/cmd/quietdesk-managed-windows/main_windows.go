package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"quietdesk/account/kernel"
	"quietdesk/account/managed"
	"quietdesk/account/managed/signin"
	"quietdesk/account/wire"
)

const servicePrincipal = `NT SERVICE\QuietDeskManaged`

func main() {
	exe, err := os.Executable()
	if err == nil {
		err = run(filepath.Join(filepath.Dir(exe), "MachineState"), os.Args[1:])
	}
	if err != nil {
		log.Fatal(err)
	}
}

func run(base string, args []string) error {
	r := managed.Runtime{Private: filepath.Join(base, "Private"), Control: filepath.Join(base, "Control"),
		Public: filepath.Join(base, "Public"), Seal: protect, Open: unprotect, WakeBinding: kernel.WindowsWakeBinding, WindowsSignInProbe: signin.Probe}
	if len(args) == 0 {
		return errors.New("specify provision, prove, status, deployment-status, disable, wake-enable, wake-disable, windows-sign-in-status, windows-sign-in-enable, windows-sign-in-disable, or update")
	}
	switch args[0] {
	case "--init":
		return initialize(&r, base)
	case "--run":
		return serve(&r)
	case "windows-sign-in-status":
		return json.NewEncoder(os.Stdout).Encode(signin.Probe())
	case "update":
		return requestUpdate(&r, args[1:])
	case "deployment-status":
		var result managed.DeploymentResult
		if err := managed.Read(filepath.Join(r.Private, managed.DeploymentResultFile), &result); err != nil {
			return errors.New("no local deployment result available")
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "status":
		var result managed.Status
		if err := managed.Read(filepath.Join(r.Public, "status.json"), &result); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	command := managed.Command{ID: hex.EncodeToString(nonce[:]), Action: args[0]}
	// The desktop can match the administrator's submitted command to its
	// public receipt without capturing output from the elevated process.
	if (command.Action == "windows-sign-in-enable" || command.Action == "windows-sign-in-disable") && len(args) >= 3 && args[len(args)-2] == "--request-id" {
		id := args[len(args)-1]
		decoded, err := hex.DecodeString(id)
		if err != nil || len(decoded) != len(nonce) || hex.EncodeToString(decoded) != id {
			return errors.New("invalid request ID")
		}
		command.ID = id
		args = args[:len(args)-2]
	}
	switch command.Action {
	case "provision":
		if len(args) < 3 || len(args) > 4 {
			return errors.New("usage: provision HTTPS-origin personal-device-UUID [certificate-SHA256]")
		}
		command.Server, command.Device = args[1], args[2]
		if len(args) == 4 {
			command.Fingerprint = args[3]
		}
	case "prove":
		if len(args) != 3 {
			return errors.New("usage: prove machine-UUID reservation-version")
		}
		version, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil {
			return errors.New("invalid reservation version")
		}
		command.Machine, command.Version = args[1], version
	case "wake-enable":
		if len(args) != 3 {
			return errors.New("usage: wake-enable site-UUID interface-name")
		}
		command.Site, command.Interface = args[1], args[2]
	case "windows-sign-in-enable":
		if len(args) != 4 || !wire.ValidDeviceUUID(args[1]) || !signin.ValidBinding(args[3]) {
			return errors.New("usage: windows-sign-in-enable machine-UUID version network-binding")
		}
		version, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil || version <= 0 {
			return errors.New("invalid machine version")
		}
		command.Machine, command.Version, command.Interface = args[1], version, args[3]
		command.ExpiresAt = time.Now().Add(2 * time.Minute).Unix()
	case "windows-sign-in-disable":
		if len(args) != 2 || !wire.ValidDeviceUUID(args[1]) {
			return errors.New("usage: windows-sign-in-disable machine-UUID")
		}
		command.Machine = args[1]
	case "disable", "wake-disable":
		if len(args) != 1 {
			return errors.New("usage: " + command.Action)
		}
	default:
		return errors.New("unknown machine command")
	}
	if err := managed.Write(filepath.Join(r.Control, "command.json"), command); err != nil {
		return err
	}
	fmt.Printf("Submitted %s. Use status to check the result.\n", command.ID)
	return nil
}

func serve(r *managed.Runtime) error {
	sid, _, _, err := windows.LookupSID("", servicePrincipal)
	if err != nil {
		return err
	}
	member, err := windows.Token(0).IsMember(sid)
	if err != nil {
		return err
	}
	if !member {
		// SCM may apply the newly configured service SID on the next Windows boot.
		_, err := os.Stdout.Write([]byte{2})
		return err
	}
	if err := r.Load(); err != nil {
		return err
	}
	defer r.Close()
	if _, err := os.Stdout.Write([]byte{1}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		cancel()
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := r.Tick(ctx); err != nil {
			log.Print("machine status update: ", err)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	shutdown, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	return r.Stop(shutdown)
}

func initialize(r *managed.Runtime, base string) error {
	sid, _, _, err := windows.LookupSID("", servicePrincipal)
	if err != nil {
		return err
	}
	if err := os.Mkdir(base, 0700); err != nil {
		return err
	}
	for _, entry := range []struct{ path, service, readers string }{
		{r.Private, "FA", ""},
		{r.Control, "FRFX", ""},
		{r.Public, "FA", "(A;OICI;FRFX;;;IU)"},
	} {
		desc, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;" +
			entry.service + ";;;" + sid.String() + ")" + entry.readers)
		if err != nil {
			return err
		}
		dacl, _, err := desc.DACL()
		if err != nil {
			return err
		}
		if err := os.Mkdir(entry.path, 0700); err != nil {
			return err
		}
		if err := windows.SetNamedSecurityInfo(entry.path, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
			return err
		}
	}
	return nil
}

func protect(data []byte) ([]byte, error) {
	input, output := blob(data), windows.DataBlob{}
	err := windows.CryptProtectData(&input, nil, nil, 0, nil,
		windows.CRYPTPROTECT_LOCAL_MACHINE|windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	return copyBlob(output, err)
}

func unprotect(data []byte) ([]byte, error) {
	input, output := blob(data), windows.DataBlob{}
	err := windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	return copyBlob(output, err)
}

func blob(data []byte) windows.DataBlob {
	return windows.DataBlob{Size: uint32(len(data)), Data: unsafe.SliceData(data)}
}

func copyBlob(output windows.DataBlob, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	data := unsafe.Slice(output.Data, output.Size)
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	defer clear(data)
	return append([]byte(nil), data...), nil
}

func requestUpdate(r *managed.Runtime, args []string) error {
	if len(args) != 2 && len(args) != 5 {
		return errors.New("usage: update rollout-UUID inspect | update rollout-UUID action version sha256 signer")
	}
	req := wire.ManagedUpdateRequest{Rollout: args[0], Action: args[1]}
	if len(args) == 5 {
		req.Package = &wire.ManagedUpdatePackage{Version: args[2], SHA256: args[3], Signer: args[4]}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	request := managed.LocalUpdateRequest{ID: hex.EncodeToString(nonce[:]), ManagedUpdateRequest: req}
	// Serialize invocation through reply consumption for the single control slot.
	lockName, err := windows.UTF16PtrFromString(filepath.Join(r.Control, "update.lock"))
	if err != nil {
		return err
	}
	lock, err := windows.CreateFile(lockName, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)
	path := filepath.Join(r.Control, managed.UpdateRequestFile)
	if err := managed.Write(path, request); err != nil {
		return err
	}
	defer os.Remove(path)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		var reply managed.LocalUpdateReply
		if err := managed.Read(filepath.Join(r.Private, managed.UpdateReplyFile), &reply); err == nil && reply.ID == request.ID {
			if reply.Error != nil {
				return *reply.Error
			}
			return json.NewEncoder(os.Stdout).Encode(reply.ManagedUpdateReply)
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("no update reply from the managed service; check its status and reconcile any outstanding claim")
}
