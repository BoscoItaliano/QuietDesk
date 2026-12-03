package web

import (
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

func (w *Web) organizationAccess(response http.ResponseWriter, request *http.Request, session *Session, actor auth.Actor, org string, data organizationView) {
	ctx := request.Context()
	status, problem := http.StatusOK, ""
	if request.Method == http.MethodPost {
		var err error
		var resumed bool
		verify := func(tx *sql.Tx) error {
			return w.Accounts.VerifyWebTOTP(ctx, tx, actor.AccountID, session.digest, collected(request, "totp"), actor.IP)
		}
		switch action := collected(request, "action"); action {
		case "save-data-rules":
			var revision int64
			revision, err = strconv.ParseInt(collected(request, "policyRevision"), 10, 64)
			if err != nil || revision < 0 {
				err = badInput("策略版本无效，请刷新后重试")
				break
			}
			var idleSeconds int
			if raw := collected(request, "idleLockSeconds"); raw != "" {
				idleSeconds, err = strconv.Atoi(raw)
				if err != nil {
					err = badInput("空闲锁定时间须为 0 或 15–60 秒")
					break
				}
			}
			err = w.Organizations.SetDataRules(ctx, actor, org, revision, wire.OrganizationDataRules{
				IdleLockSeconds:   idleSeconds,
				VerifyViewer:      collected(request, "verifyViewer") == "on",
				FilesToHost:       collected(request, "filesToHost") == "on",
				FilesToViewer:     collected(request, "filesToViewer") == "on",
				ClipboardToHost:   collected(request, "clipboardToHost") == "on",
				ClipboardToViewer: collected(request, "clipboardToViewer") == "on",
				Recording:         collected(request, "recording") == "on",
			}, collected(request, "allowPasskey") == "on", verify)
		case "verify-desktop", "passkey-start", "passkey-finish", "passkey-cancel":
			device := actor
			device.DeviceUUID = collected(request, "viewerDevice")
			target := collected(request, "targetMachine")
			idleGrant, idleChallenge := collected(request, "idleGrant"), collected(request, "idleChallenge")
			if action != "verify-desktop" {
				w.passkeyPost(response, request, session, passkeyOperation{actor: device, org: org, machine: target, idleGrant: idleGrant, idleChallenge: idleChallenge})
				return
			}
			err = w.Organizations.VerifyDesktop(ctx, device, org, target, session.digest, false, idleGrant, idleChallenge,
				func(tx *sql.Tx, _ organizations.DesktopBinding) (string, error) { return "", verify(tx) })
			resumed = idleGrant != ""
		case "require-host-access", "relax-host-access":
			err = w.Organizations.SetHostAccess(ctx, actor, org, action == "require-host-access")
		case "delegate":
			now := w.Clock.Now()
			start := now
			if raw := collected(request, "start"); raw != "" {
				start, err = time.Parse("2006-01-02T15:04", raw)
			}
			end, endErr := time.Parse("2006-01-02T15:04", collected(request, "end"))
			if err != nil || endErr != nil {
				err = auth.Reject(wire.CodeBadRequest, "请输入有效的 UTC 时间")
				break
			}
			err = w.Organizations.CreateDelegation(ctx, actor, org, organizations.Delegation{
				GroupID: collected(request, "group"), AccountID: collected(request, "account"),
				DeviceUUID: collected(request, "device"), Source: collected(request, "source"),
				StartsAt: start.Unix(), EndsAt: end.Unix(),
			})
		case "revoke-delegation":
			err = w.Organizations.RevokeDelegation(ctx, actor, org, collected(request, "delegation"))
		case "request":
			minutes, _ := strconv.ParseInt(collected(request, "minutes"), 10, 64)
			err = w.Organizations.RequestAccess(ctx, actor, org, collected(request, "delegation"), collected(request, "machine"), minutes)
		case "approved", "rejected", "revoked":
			err = w.Organizations.ReviewAccess(ctx, actor, org, collected(request, "approval"), action)
		default:
			err = auth.Reject(wire.CodeBadRequest, "无效的审批操作")
		}
		if err == nil {
			saved := "1"
			if resumed {
				saved = "idle-verified"
			}
			http.Redirect(response, request, data.Back+"&saved="+saved, http.StatusSeeOther)
			return
		}
		status, problem = displayError(err)
	}
	query := request.URL.Query()
	page, err := w.Organizations.ReadAccess(ctx, actor, org, query.Get("delegationsAfter"), query.Get("requestsAfter"))
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	fields := query.Get
	if request.Method == http.MethodPost {
		fields = request.PostForm.Get
	}
	if grant, challenge := fields("idleGrant"), fields("idleChallenge"); wire.ValidUUID(grant) && wire.ValidUUID(challenge) &&
		wire.ValidUUID(fields("targetMachine")) && wire.ValidDeviceUUID(fields("viewerDevice")) {
		data.IdleTarget, data.IdleViewer = fields("targetMachine"), fields("viewerDevice")
		data.IdleGrant, data.IdleChallenge = grant, challenge
	}
	data.Access = &page
	data.PasskeysAvailable = w.passkeys != nil
	if page.Organization.Role == wire.OrganizationTechnician {
		devices, err := w.Organizations.List(ctx, actor, wire.OrganizationListRequest{
			OrganizationID: org, View: "team-devices", After: query.Get("after"),
		})
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		data.Entries = devices.Entries
		if devices.Next != "" {
			data.NextURL = organizationURL(org, "access", devices.Next, "")
		}
	}
	for key, cursor := range map[string]string{"delegationsAfter": page.DelegationNext, "requestsAfter": page.RequestNext} {
		if cursor == "" {
			continue
		}
		values := url.Values{"view": {"access"}}
		for _, field := range []string{"delegationsAfter", "requestsAfter"} {
			if value := query.Get(field); value != "" {
				values.Set(field, value)
			}
		}
		values.Set(key, cursor)
		next := organizationHome + "/" + org + "?" + values.Encode()
		if key == "delegationsAfter" {
			data.DelegationNext = next
		} else {
			data.RequestNext = next
		}
	}
	message := ""
	switch query.Get("saved") {
	case "1":
		message = "操作已保存"
	case "idle-verified":
		message = "验证已完成。请返回 QuietDesk，等待主机重新核对会话授权。"
	}
	w.render(response, request, status, Page{Problem: problem, Title: page.Organization.Name + " · 委派与审批", View: "organizations", Session: session, Data: data, Message: message})
}
