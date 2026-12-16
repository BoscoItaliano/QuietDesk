package web

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/store"
)

type networkPage struct {
	Instances            []lines.Instance
	Form                 lines.Instance
	RequiresConfirmation bool
	GrantCounts          map[string]int
	Migrations           []lines.Migration
	MigrationBatches     []lines.MigrationBatch
	RoutingMode          string
	FixedNodeID          string
	AllowClientOverride  bool
}

func defaultInstance() lines.InstanceConfig {
	return lines.InstanceConfig{Instance: lines.Instance{Enabled: true, Isolation: "explicit", MaxAccounts: 100, MaxNodes: 1000, MaxActiveGrants: 100}}
}

func parseInstance(request *http.Request) (lines.InstanceConfig, error) {
	cfg := defaultInstance()
	cfg.ID, cfg.Name, cfg.ControlURL, cfg.ManagementURL = collected(request, "id"), collected(request, "name"), collected(request, "controlURL"), collected(request, "managementURL")
	cfg.APIKey = collected(request, "apiKey")
	cfg.Isolation = collected(request, "isolation")
	cfg.Enabled, cfg.GrantsEnabled = request.PostForm.Has("enabled"), request.PostForm.Has("grantsEnabled")
	var err error
	if cfg.MaxAccounts, err = inputNumber(request, "maxAccounts", 1, 1_000_000); err != nil {
		return cfg, err
	}
	if cfg.MaxNodes, err = inputNumber(request, "maxNodes", 1, 10_000_000); err != nil {
		return cfg, err
	}
	if cfg.MaxActiveGrants, err = inputNumber(request, "maxActiveGrants", 0, 1_000_000); err != nil {
		return cfg, err
	}
	if raw := collected(request, "expires"); raw != "" {
		expiry, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return cfg, badInput("请输入有效的密钥到期日期")
		}
		value := expiry.Unix()
		cfg.APIKeyExpiresAt = &value
	}
	return cfg, nil
}

func (w *Web) networks(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	data := networkPage{Form: defaultInstance().Instance}
	page := Page{Title: "公共网络", View: "networks", Session: session}
	if request.Method == http.MethodPost {
		id := collected(request, "id")
		action := request.PostForm.Get("action")
		var err error
		var committed bool
		message := "网络操作已完成"
		switch action {
		case "save":
			var cfg lines.InstanceConfig
			cfg, err = parseInstance(request)
			if err == nil {
				data.Form = cfg.Instance
				var saved lines.Instance
				saved, err = w.Lines.UpsertInstance(ctx, cfg, request.PostForm.Has("confirmPolicy"))
				if err == nil {
					id = saved.ID
					message = instanceStatusMessage(saved)
				}
			}
		case "enable", "disable":
			var saved lines.Instance
			saved, err = w.Lines.SetInstanceEnabled(ctx, id, action == "enable")
			if err == nil {
				message = instanceStatusMessage(saved)
			}
		case "check":
			var checked lines.Instance
			checked, err = w.Lines.CheckInstance(ctx, id)
			switch {
			case err != nil && !errors.Is(err, sql.ErrNoRows):
				reason := nodeEnrollmentFailure("headscale", err)
				w.Logger.Warn("Headscale self-check failed", "reason", reason)
				err = badInput("Headscale 自检未通过：" + reason)
			case err == nil && checked.APIKeyExpiresAt != nil && *checked.APIKeyExpiresAt <= w.Clock.Now().Unix():
				err = badInput("Headscale 管理密钥已达到后台登记的到期时间，请轮换密钥并核对到期日期。")
			case err == nil && checked.Health.PolicyFailed:
				err = badInput("Headscale 管理 API 可访问，但策略同步仍有异常。请核对实例的数据库策略模式及现有策略。")
			}
		case "delete":
			err = w.Lines.DeleteInstance(ctx, id)
		case "orphan":
			err = w.Lines.ClearOrphan(ctx, id, collected(request, "node"))
		case "drain", "resume":
			err = w.Lines.SetDrain(ctx, id, action == "drain")
			if action == "drain" {
				message = "已停止分配新账号，已分配的账号仍可使用此实例。"
			} else {
				message = "已恢复分配新账号。"
			}
		case "routing":
			allow := request.PostForm.Has("allowClientOverride")
			actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
			err = w.Lines.SetPublicNetworkPolicy(ctx, actor, wire.PublicNetworkPolicy{
				Mode:                collected(request, "routingMode"),
				FixedNodeID:         collected(request, "fixedNodeID"),
				AllowClientOverride: &allow,
			})
			id = "public-network"
		case "migrate", "migrate-batch", "rollback":
			id, committed, err = w.changeMigration(request, action)
		default:
			err = badInput("请选择线路操作")
		}
		if errors.Is(err, lines.ErrPolicyConfirmation) && (action == "enable" || action == "disable") {
			page.Problem = "实例已有其他策略，启用状态未更改。请在「编辑」中核对策略后再保存。"
		} else if errors.Is(err, lines.ErrPolicyConfirmation) {
			data.RequiresConfirmation = true
			page.Problem = "实例已有策略。确认覆盖后重新提交，新增实例时需要重新输入 API Key。"
		} else if err != nil && !committed {
			_, page.Problem = displayError(err)
		} else if action == "routing" {
			page.Message = "公共网络调度模式已保存"
		} else {
			if auditErr := w.record(ctx, w.DB, session, request, "admin.network."+action, id); auditErr != nil {
				page.Problem = "网络操作已执行，审计写入失败。"
			} else if err != nil {
				page.Problem = "账号分配已更新，旧策略尚待确认。请查看实例健康状态。"
			} else if action == "migrate-batch" {
				page.Message = "批量迁移已加入队列"
			} else {
				page.Message = message
			}
		}
	}
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	data.RoutingMode, data.FixedNodeID, data.AllowClientOverride = settings.PublicNetwork.Effective()
	data.Instances, err = w.Lines.ListInstances(ctx)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	data.GrantCounts, err = w.Lines.ActiveGrantCounts(ctx)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	data.Migrations, err = w.Lines.Migrations(ctx)
	if err == nil {
		data.MigrationBatches, err = w.Lines.MigrationBatches(ctx)
	}
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	if editing := request.URL.Query().Get("id"); editing != "" && request.Method == http.MethodGet {
		for _, instance := range data.Instances {
			if instance.ID == editing {
				data.Form = instance
				break
			}
		}
		if data.Form.ID == "" {
			w.errorPage(response, request, session, http.StatusNotFound, "实例不存在")
			return
		}
	}
	page.Data = data
	w.render(response, request, http.StatusOK, page)
}

func instanceStatusMessage(item lines.Instance) string {
	if !item.Enabled {
		return "实例已停用，所有账号均无法通过此实例互通。账号和节点记录已保留。"
	}
	if item.Drain {
		return "实例已启用，仅限已分配的账号使用。"
	}
	return "实例已启用。"
}

type limitForm struct {
	ID, Label string
	Value     config.Bucket
}
type settingsPage struct {
	Settings                  config.Settings
	SMTP                      mail.StoredConfig
	SMTPAvailable, SMTPStored bool
	Platforms                 []string
	RateLimits                []limitForm
	CertDays                  int64
	PersonalLineAllowlist     string
	IDSecurity                wire.IDSecurityPolicy
}

var platforms = []string{"macos", "windows", "ios", "android"}

type limitField struct {
	id, label   string
	selectValue func(*config.Limits) *config.Bucket
}

var limitFields = []limitField{
	{"loginIP", "登录（来源 IP）", func(p *config.Limits) *config.Bucket { return &p.LoginIP }},
	{"loginFailures", "登录失败（账号）", func(p *config.Limits) *config.Bucket { return &p.LoginFailures }},
	{"registerIP", "注册（来源 IP）", func(p *config.Limits) *config.Bucket { return &p.RegisterIP }},
	{"mail", "发送邮件（邮箱）", func(p *config.Limits) *config.Bucket { return &p.MailPerAddress }},
	{"deviceCode", "设备码（来源 IP）", func(p *config.Limits) *config.Bucket { return &p.DeviceCodeIP }},
	{"deviceAPI", "接口（设备）", func(p *config.Limits) *config.Bucket { return &p.DeviceAPI }},
	{"enrollment", "入网密钥（设备与线路）", func(p *config.Limits) *config.Bucket { return &p.Enrollment }},
}

type onlineRecipient struct {
	account, uuid string
	epoch         int64
}

func (w *Web) policyRecipients(ctx context.Context) ([]onlineRecipient, error) {
	rows, err := w.DB.QueryContext(ctx, `SELECT d.account_id,d.uuid,d.presence_epoch FROM devices d JOIN accounts a ON a.id=d.account_id WHERE d.status='active' AND a.status='active'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []onlineRecipient
	for rows.Next() {
		var peer onlineRecipient
		if err := rows.Scan(&peer.account, &peer.uuid, &peer.epoch); err != nil {
			return nil, err
		}
		all = append(all, peer)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	online := all[:0]
	for _, peer := range all {
		if w.Presence.IsOnline(peer.account, peer.uuid, peer.epoch) {
			online = append(online, peer)
		}
	}
	return online, nil
}

func (w *Web) settings(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	page := Page{Title: "服务设置", View: "settings", Session: session}
	if request.Method == http.MethodPost && request.PostForm.Get("action") == "personal-lines" {
		actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
		var allowlist []string
		for _, item := range strings.Split(request.PostForm.Get("personalLineAllowlist"), "\n") {
			if item = strings.TrimSpace(item); item != "" {
				allowlist = append(allowlist, item)
			}
		}
		if err := w.Lines.SetPersonalPolicy(ctx, actor, request.PostForm.Has("personalLines"), allowlist); err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, "/admin/settings", http.StatusSeeOther)
		return
	}
	if request.Method == http.MethodPost {
		if err := w.setSettings(request, session); err != nil {
			_, page.Problem = displayError(err)
		} else {
			page.Message = "设置已保存"
		}
	}
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	smtp, stored, err := w.Mail.Describe(ctx)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	if !stored {
		smtp.Port = 587
	}
	settings.PublicURL = settings.Origin(w.PublicURL)
	data := settingsPage{
		Settings: settings, SMTP: smtp, SMTPAvailable: w.Mail.Available(), SMTPStored: stored,
		Platforms: platforms, CertDays: settings.Policy.CertTTL / 86400,
		PersonalLineAllowlist: strings.Join(settings.PersonalLineAllowlist, "\n"),
		IDSecurity:            settings.Policy.IDConnect.Effective(),
	}
	for _, field := range limitFields {
		data.RateLimits = append(data.RateLimits, limitForm{field.id, field.label, *field.selectValue(&settings.Limits)})
	}
	page.Data = data
	w.render(response, request, http.StatusOK, page)
}

func (w *Web) setSettings(request *http.Request, session *Session) error {
	ctx := request.Context()
	action := request.PostForm.Get("action")
	var peers []onlineRecipient
	var err error
	if action == "policy" || action == "id-policy" {
		peers, err = w.policyRecipients(ctx)
		if err != nil {
			return err
		}
	}
	return store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		switch action {
		case "abuse-policy":
			if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
				return updateAbuseSettings(request, settings)
			}); err != nil {
				return err
			}
			return w.record(ctx, tx, session, request, "abuse.settings", "server")
		case "retention":
			if err := updateRetention(request, tx); err != nil {
				return err
			}
		case "policy":
			if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
				settings.Registration = collected(request, "registration")
				if settings.Registration != wire.RegistrationClosed {
					available, err := w.Mail.AvailableIn(ctx, tx)
					if err != nil {
						return err
					}
					if !available {
						return badInput("配置邮件服务后才可开放注册")
					}
				}
				settings.PublicURL = collected(request, "origin")
				if !wire.ValidServerURL(settings.PublicURL, true) {
					return badInput("请输入有效的 HTTPS 对外地址")
				}
				days, err := inputNumber(request, "certDays", 1, 30)
				if err != nil {
					return err
				}
				settings.Policy.CertTTL = int64(days) * 86400
				if settings.Policy.PresenceInterval, err = inputNumber(request, "presence", 1, 89); err != nil {
					return err
				}
				if settings.AuditDays, err = inputNumber(request, "auditDays", 1, 3650); err != nil {
					return err
				}
				if settings.POWBits, err = inputNumber(request, "powBits", 8, 26); err != nil {
					return err
				}
				for _, platform := range platforms {
					version := collected(request, "min-"+platform)
					if version != "" && !devices.ValidUpdateMetadata(version, nil) {
						return badInput("最低客户端版本使用三段版本号")
					}
					settings.Policy.MinClient[platform] = version
				}
				for _, field := range limitFields {
					limit := field.selectValue(&settings.Limits)
					if limit.Count, err = inputNumber(request, field.id+"-count", 1, 100000); err != nil {
						return err
					}
					if limit.Seconds, err = inputNumber(request, field.id+"-seconds", 1, 365*86400); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return err
			}
		case "id-policy":
			if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
				settings.IDConnect = request.PostForm.Has("idConnect")
				settings.TemporaryAssist = request.PostForm.Has("temporaryAssist")
				fields := []struct {
					name    string
					value   *int
					ceiling int
				}{
					{"sessionAccount", &settings.Limits.SessionAccount.Count, 100000},
					{"sessionTarget", &settings.Limits.SessionTarget.Count, 100000},
					{"sessionConcurrent", &settings.Limits.SessionConcurrent, 100000},
					{"failureThreshold", &settings.Limits.SessionFailureThreshold, 100000},
					{"suspendSeconds", &settings.Limits.SessionSuspendSeconds, 365 * 86400},
				}
				for _, field := range fields {
					value, err := inputNumber(request, field.name, 1, field.ceiling)
					if err != nil {
						return err
					}
					*field.value = value
				}
				return nil
			}); err != nil {
				return err
			}
		case "id-security-policy":
			if err := w.setIDSecurityPolicy(request, tx, session); err != nil {
				return err
			}
		case "relay-usage":
			policy, err := relayUsageFields(request, false)
			if err != nil {
				return err
			}
			if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
				settings.Relay = policy.Apply(settings.Relay)
				return nil
			}); err != nil {
				return err
			}
		case "two-factor-policy":
			policy := collected(request, "twoFactorPolicy")
			switch policy {
			case config.TwoFactorOff, config.TwoFactorAdmins, config.TwoFactorAll:
			default:
				return badInput("请选择有效的两步验证范围")
			}
			var role string
			if err := tx.QueryRowContext(ctx, `SELECT role FROM accounts WHERE id=? AND status='active'`, session.Account.ID).Scan(&role); err != nil {
				return err
			}
			if role != "superadmin" {
				return auth.Reject(wire.CodeNotAllowed, "没有权限修改两步验证策略")
			}
			if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
				settings.TwoFactorPolicy = policy
				return nil
			}); err != nil {
				return err
			}
			return w.audit.Write(ctx, tx, audit.Entry{ActorKind: "admin", ActorID: session.Account.ID,
				Action: "admin.settings.two-factor-policy", Target: "server", IP: w.ClientIP(request), Detail: map[string]any{"policy": policy}})
		case "smtp":
			port, err := inputNumber(request, "port", 1, 65535)
			if err != nil {
				return err
			}
			if err := w.Mail.Set(ctx, tx, mail.SMTP{Host: collected(request, "host"), Port: port, From: collected(request, "from"), Username: collected(request, "username"), Password: request.PostForm.Get("password"), ImplicitTLS: request.PostForm.Has("implicitTLS")}); err != nil {
				return badInput("请检查 SMTP 地址、发件人和凭据")
			}
		case "smtp-clear":
			settings, err := config.Read(ctx, tx)
			if err != nil {
				return err
			}
			if settings.Registration != wire.RegistrationClosed && !w.Mail.Fallback.Available() {
				return badInput("关闭注册后才能移除邮件服务")
			}
			if err := w.Mail.Clear(ctx, tx); err != nil {
				return err
			}
		default:
			return badInput("请选择设置操作")
		}
		for _, peer := range peers {
			if err := w.Events.Publish(ctx, tx, events.Notification{AccountID: peer.account, DeviceUUID: peer.uuid, Type: wire.EventPolicyChanged}); err != nil {
				return err
			}
		}
		return w.record(ctx, tx, session, request, "admin.settings."+action, "server")
	})
}

func (w *Web) setIDSecurityPolicy(request *http.Request, tx *sql.Tx, session *Session) error {
	ctx := request.Context()
	length, err := inputNumber(request, "idMinFixedPassword", 8, 64)
	if err != nil {
		return err
	}
	policy := wire.IDSecurityPolicy{
		MinCodeStyle: collected(request, "idMinCodeStyle"), MinFixedPassword: length,
		AllowManual: request.PostForm.Has("idAllowManual"), AllowFixedPassword: request.PostForm.Has("idAllowFixedPassword"),
	}
	if !policy.Valid() {
		return badInput("请选择有效的验证码最低形态")
	}
	var role string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM accounts WHERE id=? AND status='active'`, session.Account.ID).Scan(&role); err != nil {
		return err
	}
	if role != "superadmin" {
		return auth.Reject(wire.CodeNotAllowed, "没有权限修改 ID 连接最低策略")
	}
	var changed bool
	if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
		changed = settings.Policy.IDConnect.Effective() != policy
		if changed {
			settings.Policy.IDConnect = &policy
		}
		return nil
	}); err != nil || !changed {
		return err
	}
	return w.publishAccountPolicyChange(ctx, tx)
}

func (w *Web) publishAccountPolicyChange(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT a.id FROM accounts a
		WHERE a.status='active' AND EXISTS (SELECT 1 FROM devices d WHERE d.account_id=a.id AND d.status='active')`)
	if err != nil {
		return err
	}
	var recipients []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		recipients = append(recipients, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, account := range recipients {
		if err := w.Events.Publish(ctx, tx, events.Notification{AccountID: account, Type: wire.EventPolicyChanged}); err != nil {
			return err
		}
	}
	return nil
}
