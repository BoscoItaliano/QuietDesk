// Package managed runs the machine identity lifecycle independently of desktop accounts.
package managed

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/bridge"
	"quietdesk/account/managed/signin"
	"quietdesk/account/wire"
)

type Command struct {
	ID          string `json:"id"`
	Action      string `json:"action"`
	Server      string `json:"server,omitempty"`
	Device      string `json:"device,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Machine     string `json:"machine,omitempty"`
	Version     int64  `json:"version,omitempty"`
	Site        string `json:"site,omitempty"`
	Interface   string `json:"interface,omitempty"`
	ExpiresAt   int64  `json:"expiresAt,omitempty"`
}

type Status struct {
	WindowsSignInEnabled bool                             `json:"windowsSignInEnabled,omitempty"`
	WindowsSignInState   string                           `json:"windowsSignInState,omitempty"`
	WakeSite             string                           `json:"wakeSite,omitempty"`
	WakeIssue            string                           `json:"wakeIssue,omitempty"`
	Command              string                           `json:"command,omitempty"`
	Reservation          *wire.ManagedMachineOwnerRequest `json:"reservation,omitempty"`
	Server               string                           `json:"server,omitempty"`
	Machine              *wire.ManagedMachineStatus       `json:"machine,omitempty"`
	ReportError          *kernel.Error                    `json:"reportError,omitempty"`
	Disabled             bool                             `json:"disabled,omitempty"`
	Retired              bool                             `json:"retired,omitempty"`
	Error                *kernel.Error                    `json:"error,omitempty"`
}

type windowsWake struct {
	Site, Interface, Binding string
}

type enrollment struct {
	SignInBinding string                          `json:"windowsSignInBinding,omitempty"`
	Wake          *windowsWake                    `json:"wake,omitempty"`
	Credential    kernel.MachineIdentity          `json:"credential"`
	Key           []byte                          `json:"key"`
	Version       int64                           `json:"version"`
	Proposal      wire.ManagedMachineOwnerRequest `json:"proposal"`
	Server        string                          `json:"server"`
	Command       string                          `json:"command"`
	Retired       bool                            `json:"retired"`
}

type Runtime struct {
	Private, Control, Public string
	Seal, Open               func([]byte) ([]byte, error)
	AllowLoopback            bool
	WakeBinding              func(string) (string, error)
	WindowsSignInProbe       func() signin.Status
	signInAddress            string
	state                    *enrollment
	bridge                   *bridge.Bridge
	status                   Status
	nextReport               time.Time
	publishStatus            bool
}

func (r *Runtime) Close() {
	if r.bridge != nil {
		r.bridge.Close()
		r.bridge = nil
	}
	if r.state != nil {
		clear(r.state.Credential.Seed)
		clear(r.state.Key)
		r.state = nil
	}
}

func (r *Runtime) Load() error {
	r.publishStatus = true
	path := filepath.Join(r.Private, "identity.dat")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		var status Status
		if Read(filepath.Join(r.Public, "status.json"), &status) == nil && status.Disabled {
			r.status = status
		}
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := r.Open(raw)
	if err != nil {
		return err
	}
	defer clear(plain)
	var state enrollment
	if err := json.Unmarshal(plain, &state); err != nil {
		return err
	}
	r.state = &state
	r.status = Status{Command: state.Command, Reservation: &state.Proposal, Server: state.Server, Retired: state.Retired}
	return nil
}

func (r *Runtime) Tick(ctx context.Context) error {
	r.refreshSignIn()
	var command Command
	err := Read(filepath.Join(r.Control, "command.json"), &command)
	switch {
	case err == nil && command.ID != r.status.Command:
		r.status.Error = nil
		if err := r.apply(ctx, command); err != nil {
			public := kernel.PublicError(err)
			r.status.Error = &public
		}
		r.refreshSignIn()
		r.status.Command = command.ID
		r.publishStatus = true
	case err == nil || errors.Is(err, fs.ErrNotExist):
		if r.state != nil && !r.state.Retired && r.state.Version > 0 && !time.Now().Before(r.nextReport) {
			role := wire.ManagedMachineRole("")
			if r.status.Machine != nil && r.status.Machine.State == wire.MachineBound {
				role = wire.MachineAgent
			}
			r.report(ctx, role)
			r.nextReport = time.Now().Add(25 * time.Second)
			if r.state != nil {
				if err := ProcessDeployment(r.Control, r.Private, r.state.Proposal.ID, r.state.Version,
					func(req wire.MachineEnrollmentRequest) (wire.MachineEnrollmentReceipt, error) {
						var receipt wire.MachineEnrollmentReceipt
						b, err := r.channel()
						if err == nil {
							err = call(ctx, b, "machine.enroll", map[string]any{"credential": r.state.Credential, "request": req}, &receipt)
						}
						return receipt, err
					}); err != nil {
					return err
				}
			}
			r.publishStatus = true
			if role == "" && r.status.Machine != nil && r.status.Machine.State == wire.MachineBound {
				r.report(ctx, wire.MachineAgent)
			}
		}
	default:
		return err
	}
	if r.state != nil && !r.state.Retired && r.state.Version > 0 {
		if err := ProcessUpdate(r.Control, r.Private, r.state.Version, func(req wire.ManagedUpdateRequest) (wire.ManagedUpdateReply, error) {
			var reply wire.ManagedUpdateReply
			b, err := r.channel()
			if err == nil {
				err = call(ctx, b, "machine.update", map[string]any{"credential": r.state.Credential, "request": req}, &reply)
			}
			return reply, err
		}); err != nil {
			return err
		}
	}
	r.runWake(ctx)
	if r.status.Retired {
		r.refreshSignIn()
	}
	if r.publishStatus {
		if err := Write(filepath.Join(r.Public, "status.json"), r.status); err != nil {
			return err
		}
		r.publishStatus = false
	}
	return nil
}

func (r *Runtime) Stop(ctx context.Context) error {
	if r.status.WindowsSignInEnabled {
		r.status.WindowsSignInState = "stopped"
		r.publishStatus = true
	}
	if r.status.WakeSite != "" {
		r.status.WakeIssue = "受管服务已停止代发"
		r.publishStatus = true
	}
	if r.status.Machine != nil && r.status.Machine.State == wire.MachineBound && r.status.Machine.OnlineRole != "" {
		r.report(ctx, wire.MachineOffline)
		r.publishStatus = true
	}
	if r.publishStatus {
		return Write(filepath.Join(r.Public, "status.json"), r.status)
	}
	return nil
}

func (r *Runtime) apply(ctx context.Context, command Command) error {
	switch command.Action {
	case "windows-sign-in-enable", "windows-sign-in-disable":
		return r.configureSignIn(ctx, command)
	case "wake-enable", "wake-disable":
		return r.configureWake(command)
	case "provision":
		if r.state != nil {
			return kernel.Error{Code: "already_configured", Message: "请先停用当前机器身份"}
		}
		return r.provision(ctx, command)
	case "prove":
		if r.state == nil || r.state.Retired || r.state.Proposal.ID != command.Machine || command.Version <= 0 {
			return kernel.ErrInvalid
		}
		status, err := r.send(ctx, command.Version, "")
		if err != nil {
			return err
		}
		state := *r.state
		state.Version, state.Command = status.Version, command.ID
		if err := r.save(&state); err != nil {
			return err
		}
		r.state, r.status.Machine = &state, status
		r.nextReport = time.Time{}
		return nil
	case "disable":
		if r.state == nil {
			r.status = Status{Disabled: true}
			return nil
		}
		path := filepath.Join(r.Private, "identity.dat")
		if err := os.Remove(path); err != nil {
			return err
		}
		var err error
		if r.status.Machine != nil && r.status.Machine.State == wire.MachineBound {
			_, err = r.send(ctx, r.state.Version, wire.MachineOffline)
			if err != nil && kernel.PublicError(err).Code == string(wire.CodeDeviceRevoked) {
				err = nil
			}
		}
		r.Close()
		r.status = Status{Disabled: true}
		return err
	default:
		return kernel.ErrInvalid
	}
}

func (r *Runtime) provision(ctx context.Context, command Command) error {
	if err := os.RemoveAll(filepath.Join(r.Private, "kernel")); err != nil {
		return err
	}
	state := &enrollment{Command: command.ID, Server: strings.TrimSpace(command.Server), Key: make([]byte, 32)}
	if _, err := rand.Read(state.Key); err != nil {
		return err
	}
	r.state = state
	committed := false
	defer func() {
		if !committed {
			r.Close()
		}
	}()
	b, err := r.channel()
	if err != nil {
		return err
	}
	var probe kernel.ServerProbe
	if err := call(ctx, b, "account.server.set", map[string]string{"url": state.Server, "fingerprint": command.Fingerprint}, &probe); err != nil {
		return err
	}
	if probe.NeedsPin {
		return kernel.Error{Code: "certificate_pin_required", Message: "请独立核对证书 SHA-256 指纹后重试 · " + probe.Fingerprint}
	}
	if err := call(ctx, b, "machine.new", struct{}{}, &state.Credential); err != nil {
		return err
	}
	if err := call(ctx, b, "machine.reservation", map[string]any{"credential": state.Credential, "deviceUUID": command.Device}, &state.Proposal); err != nil {
		return err
	}
	if err := r.save(state); err != nil {
		return err
	}
	committed = true
	r.status = Status{Reservation: &state.Proposal, Server: state.Server}
	return nil
}

func (r *Runtime) channel() (*bridge.Bridge, error) {
	if r.bridge != nil {
		return r.bridge, nil
	}
	foreground := false
	b := bridge.New(kernel.Options{StateDir: filepath.Join(r.Private, "kernel"), AllowLoopbackHTTP: r.AllowLoopback})
	_, err := b.Start(bridge.StartParams{StorageKey: base64.StdEncoding.EncodeToString(r.state.Key), Foreground: &foreground,
		Device: kernel.DeviceMetadata{Name: "QuietDesk Managed", Platform: "windows"}})
	if err != nil {
		b.Close()
		return nil, err
	}
	r.bridge = b
	return b, nil
}

func (r *Runtime) send(ctx context.Context, version int64, role wire.ManagedMachineRole) (*wire.ManagedMachineStatus, error) {
	b, err := r.channel()
	if err != nil {
		return nil, err
	}
	var status wire.ManagedMachineStatus
	request := wire.ManagedMachineRuntimeRequest{Version: version, Role: role, HealthCapable: role == wire.MachineAgent}
	if role == wire.MachineAgent && r.status.Machine != nil && r.status.Machine.CanPublishWindowsSignIn && r.state.SignInBinding != "" {
		request.WindowsSignInAddress = r.signInAddress
	}
	report := func(status *wire.ManagedMachineStatus) error {
		return call(ctx, b, "machine.report", map[string]any{"credential": r.state.Credential, "request": request}, status)
	}
	err = report(&status)
	if err != nil && request.WindowsSignInAddress != "" && kernel.PublicError(err).Code == string(wire.CodeBadRequest) {
		// A server rollback must not interrupt normal presence and wake reports.
		request.WindowsSignInAddress = ""
		status = wire.ManagedMachineStatus{}
		err = report(&status)
	}
	if err == nil && status.HealthGrant != nil {
		request.Health = CollectHealth(r.Private, *status.HealthGrant)
		if request.Health != nil {
			var next wire.ManagedMachineStatus
			if report(&next) == nil {
				status = next
			}
		}
	}
	status.HealthGrant = nil
	status.WakeChallenge = ""
	return &status, err
}

func (r *Runtime) report(ctx context.Context, role wire.ManagedMachineRole) {
	status, err := r.send(ctx, r.state.Version, role)
	if err == nil {
		r.status.Machine = status
		r.status.ReportError = nil
		return
	}
	public := kernel.PublicError(err)
	// Keep the last acknowledged lease. Its timestamp is still authoritative.
	r.status.ReportError = &public
	if public.Code == string(wire.CodeDeviceRevoked) {
		state := *r.state
		state.Retired = true
		if err := r.save(&state); err == nil {
			r.state = &state
			r.status.Retired = true
		}
		r.status.Machine = nil
	}
}

func (r *Runtime) save(state *enrollment) error {
	plain, err := json.Marshal(state)
	if err != nil {
		return err
	}
	defer clear(plain)
	sealed, err := r.Seal(plain)
	if err != nil {
		return err
	}
	return replace(filepath.Join(r.Private, "identity.dat"), sealed)
}

func call(ctx context.Context, b *bridge.Bridge, op string, params any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	defer clear(data)
	reply := b.Dispatch(ctx, bridge.Request{ID: 1, Op: op, Params: data})
	if reply.Error != nil {
		return *reply.Error
	}
	result, err := json.Marshal(reply.Result)
	if err != nil {
		return err
	}
	defer clear(result)
	return json.Unmarshal(result, out)
}

func Read(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func Write(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return replace(path, data)
}

func replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
