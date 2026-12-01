package kernel

import (
	"strconv"
	"strings"

	"quietdesk/account/wire"
)

type lineLoginRequest struct {
	kind, controlURL string
}

func (k *Kernel) StartLineLogin(id string) error {
	if wire.IsPlatformLineID(id) || !wire.ValidLineID(id) {
		return ErrInvalid
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, err := k.lineSessionLocked(); err != nil {
		return err
	}
	for _, line := range k.state.Lines {
		if line.ID != id {
			continue
		}
		if line.Enrollment != "interactive" {
			return ErrInvalid
		}
		if k.nodes == nil || !k.maintenanceAllowed() || !line.Available || k.state.DisabledLines[id] {
			return errLine
		}
		for _, view := range k.lineViews {
			if view.ID == id && view.State == "running" && view.ControlURL == line.ControlURL {
				return nil
			}
		}
		if k.lineLogins == nil {
			k.lineLogins = make(map[string]lineLoginRequest)
		}
		k.lineLogins[id] = lineLoginRequest{kind: line.Kind, controlURL: line.ControlURL}
		k.invalidateLinesLocked()
		k.notifyLocked()
		return nil
	}
	return Error{"not_found", "未找到指定线路"}
}

func (k *Kernel) takeLineLogin(pass linePass, line wire.Line) bool {
	request, ok := pass.logins[line.ID]
	if !ok {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.sessionCurrentLocked(pass.active) || pass.epoch != k.lineEpoch || k.lineLogins[line.ID] != request {
		return false
	}
	delete(k.lineLogins, line.ID)
	return line.Enrollment == "interactive" && request.kind == line.Kind && request.controlURL == line.ControlURL
}

func (k *Kernel) lineStatus(pass linePass, r *lineRuntime) (status NodeStatus, err error) {
	if k.takeLineLogin(pass, r.line) {
		err = k.nodes.call(func(c NodeController) error {
			if err := pass.active.ctx.Err(); err != nil {
				return err
			}
			status, err = c.Login(r.line.ID, "")
			return err
		})
		r.interactiveStarted = err == nil
		return
	}
	err = k.nodes.call(func(c NodeController) error {
		if err := pass.active.ctx.Err(); err != nil {
			return err
		}
		status, err = c.Status(r.line.ID)
		return err
	})
	return
}

func (k *Kernel) setInteractiveView(r *lineRuntime, raw string) {
	r.view.State, r.view.Message = "needsLogin", "等待网页登录"
	if !r.interactiveStarted {
		return
	}
	login, err := wire.ValidTailnetAuthURL(raw, r.line.ControlURL)
	if err != nil {
		r.view.State, r.view.Message = "error", wire.ErrInvalidTailnetAuthURL.Error()
		return
	}
	r.view.AuthURL = login
}

func (r *lineRuntime) setProblem(problem string) bool {
	var message string
	switch problem {
	case NodeProblemInvalidKey:
		message = "入网密钥无效或已过期"
	case NodeProblemControlUnavailable:
		message = "无法连接组网控制服务器"
	default:
		return false
	}
	r.view.State, r.view.Message = "error", message
	r.running, r.registeredIP = false, ""
	return true
}

func (r *lineRuntime) enrollmentMessage() string {
	if r.line.Kind != "platform" {
		return "个人线路入网失败，请检查密钥或组网服务"
	}
	return "账号入网失败，稍后自动重试"
}

func lineConfig(line wire.Line) LineConfig {
	return LineConfig{ID: line.ID, Kind: line.Kind, ControlURL: line.ControlURL, Hostname: line.Hostname}
}

func sameLineExpiry(a, b wire.Line) bool {
	if a.CredentialExpiresAt == nil || b.CredentialExpiresAt == nil {
		return a.CredentialExpiresAt == b.CredentialExpiresAt
	}
	return *a.CredentialExpiresAt == *b.CredentialExpiresAt
}

func validPersonalLine(line wire.Line, loopback bool) bool {
	if wire.IsPlatformLineID(line.ID) || !wire.ValidDeviceName(line.Name) ||
		line.Kind == "headscale" && !wire.ValidTailnetControlURL(line.ControlURL, loopback) ||
		line.Kind == "tailscale" && line.ControlURL != "" {
		return false
	}
	switch line.Enrollment {
	case "managed", "interactive":
		return line.CredentialExpiresAt == nil
	case "shared_key":
		return line.CredentialExpiresAt == nil || *line.CredentialExpiresAt > 0
	default:
		return false
	}
}

func personalLineHostname(name string, nid int) string {
	const prefix = "quietdesk-"
	const maxSuffixLength = 63 - len(prefix)
	var suffix strings.Builder
	separator := false
	for _, char := range strings.ToLower(name) {
		if !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9') {
			separator = suffix.Len() > 0
			continue
		}
		if separator && suffix.Len() < maxSuffixLength-1 {
			suffix.WriteByte('-')
		}
		if suffix.Len() >= maxSuffixLength {
			break
		}
		suffix.WriteByte(byte(char))
		separator = false
	}
	if suffix.Len() == 0 {
		return prefix + strconv.Itoa(nid)
	}
	return prefix + suffix.String()
}
