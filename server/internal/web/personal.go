package web

import (
	"context"
	"database/sql"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/relay"
	"quietdesk/server/internal/store"

	"rsc.io/qr"
)

func qrImage(payload string) (template.URL, error) {
	code, err := qr.Encode(payload, qr.M)
	if err != nil {
		return "", err
	}
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG())), nil
}

type deviceItem struct {
	UUID, Name, Platform, Version, AccountID, Username, Status string
	NID                                                        int
	LastSeen                                                   int64
	Online, Manageable                                         bool
}

type deviceFilter struct {
	Label, URL string
	Count      int
	Selected   bool
}

type devicePage struct {
	Pager                                     pagination
	All                                       deviceFilter
	States, Platforms                         []deviceFilter
	Admin                                     bool
	Items                                     []deviceItem
	Query, Platform, Online, Version, Account string
	MatchesLimit                              bool
	Total, OnlineCount                        int
	Approvals                                 []wire.DeviceApprovalSummary
}

// Each dimension counts rows matching the other dimension, before pagination.
type deviceCounts struct {
	online, offline int
	byPlatform      map[string]int
}

func (c *deviceCounts) match(p *devicePage, item deviceItem) bool {
	platform := p.Platform == "" || p.Platform == item.Platform
	online := p.Online == "" || (p.Online == "yes") == item.Online
	if platform {
		if item.Online {
			c.online++
		} else {
			c.offline++
		}
	}
	if online {
		c.byPlatform[item.Platform]++
	} else {
		// Keep the platform listed with a zero count while the other state is selected.
		c.byPlatform[item.Platform] += 0
	}
	return platform && online
}

func (p *devicePage) paginate(total int, counts deviceCounts) {
	const path = "/admin/devices"
	p.Pager.finish(path, "台设备", total, url.Values{
		"q": {p.Query}, "platform": {p.Platform}, "version": {p.Version}, "account": {p.Account}, "online": {p.Online},
	})
	node := func(label, key, value string, count int) deviceFilter {
		query := p.Pager.query()
		selected := query.Get(key) == value
		switch {
		case key == "":
			selected = p.Platform == "" && p.Online == ""
			query.Del("online")
			query.Del("platform")
		case selected:
			query.Del(key)
		default:
			query.Set(key, value)
		}
		return deviceFilter{Label: label, URL: path + "?" + query.Encode(), Count: count, Selected: selected}
	}
	p.All = node("全部设备", "", "", p.Total)
	p.States = []deviceFilter{node("在线", "online", "yes", counts.online), node("离线", "online", "no", counts.offline)}
	for _, platform := range platforms {
		p.Platforms = append(p.Platforms, node(platform, "platform", platform, counts.byPlatform[platform]))
	}
	// Devices also report platforms that have no minimum-version policy, such as linux.
	var reported []string
	for platform := range counts.byPlatform {
		if !slices.Contains(platforms, platform) {
			reported = append(reported, platform)
		}
	}
	slices.Sort(reported)
	for _, platform := range reported {
		p.Platforms = append(p.Platforms, node(platform, "platform", platform, counts.byPlatform[platform]))
	}
}

func (w *Web) deviceList(ctx context.Context, session *Session, filters devicePage) (devicePage, error) {
	var account string
	if !filters.Admin {
		account = session.Account.ID
	}
	rows, err := w.DB.QueryContext(ctx, `SELECT d.uuid,d.nid,d.name,d.platform,d.app_version,d.account_id,a.username,
		d.status,COALESCE(d.last_seen_at,0),d.presence_epoch,a.role
		FROM devices d JOIN accounts a ON a.id=d.account_id
		WHERE (?='' OR (d.account_id=? AND d.status='active'))
		AND (?='' OR cast(d.nid AS TEXT)=? OR instr(lower(d.name),lower(?))>0)
		AND (?='' OR d.app_version=?) AND (?='' OR a.username=?)
		ORDER BY d.status,d.nid`, account, account, filters.Query, filters.Query, filters.Query,
		filters.Version, filters.Version, filters.Account, filters.Account)
	if err != nil {
		return filters, err
	}
	defer rows.Close()
	// Snapshot the rows before querying presence, whose update path acquires the presence lock before the database.
	type pending struct {
		item  deviceItem
		epoch int64
		role  string
	}
	var items []pending
	for rows.Next() {
		var data pending
		i := &data.item
		if err := rows.Scan(&i.UUID, &i.NID, &i.Name, &i.Platform, &i.Version, &i.AccountID, &i.Username, &i.Status, &i.LastSeen, &data.epoch, &data.role); err != nil {
			return filters, err
		}
		items = append(items, data)
	}
	if err := rows.Err(); err != nil {
		return filters, err
	}
	rows.Close()
	// admin() needs only totals. The two personal views still share the original 250-row limit.
	paged := filters.Admin && filters.Pager.Size != 0
	var counts deviceCounts
	if paged {
		counts.byPlatform = make(map[string]int)
	}
	matched := items[:0]
	for _, data := range items {
		i := &data.item
		i.Online = i.Status == "active" && w.Presence.IsOnline(i.AccountID, i.UUID, data.epoch)
		filters.Total++
		if i.Online {
			filters.OnlineCount++
		}
		if filters.Admin {
			if paged && counts.match(&filters, *i) {
				matched = append(matched, data)
			}
			continue
		}
		if len(filters.Items) >= 250 {
			filters.MatchesLimit = true
			continue
		}
		i.Manageable = i.Status == "active"
		filters.Items = append(filters.Items, *i)
	}
	if paged {
		filters.paginate(len(matched), counts)
		start := filters.Pager.offset()
		for _, data := range matched[start:min(start+filters.Pager.Size, len(matched))] {
			item := data.item
			item.Manageable = item.Status == "active" && (session.Account.Role == "superadmin" || data.role == "user")
			filters.Items = append(filters.Items, item)
		}
	}
	return filters, nil
}

func (w *Web) me(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	list, err := w.deviceList(ctx, session, devicePage{})
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	var network, accountName string
	var online int
	for _, device := range list.Items {
		if device.Online {
			online++
		}
	}
	account, err := w.Accounts.Get(ctx, session.Account.ID)
	if err == nil {
		accountName = account.Username
		rows, queryErr := w.DB.QueryContext(ctx, `SELECT i.name FROM account_hs h JOIN hs_instances i ON i.id=h.instance_id WHERE h.account_id=? ORDER BY i.id`, account.ID)
		if queryErr != nil {
			err = queryErr
		} else {
			var names []string
			for rows.Next() {
				var name string
				if scanErr := rows.Scan(&name); scanErr != nil {
					err = scanErr
					break
				}
				names = append(names, name)
			}
			if err == nil {
				err = rows.Err()
			}
			rows.Close()
			if err == nil && len(names) > 0 {
				settings, cfgErr := config.Read(ctx, w.DB)
				if cfgErr != nil {
					err = cfgErr
				} else {
					mode, _, _ := settings.PublicNetwork.Effective()
					joined := ""
					for idx, name := range names {
						if idx > 0 {
							joined += "、"
						}
						joined += name
					}
					if mode == wire.PublicNetworkModeFixed {
						network = "固定节点 · " + joined
					} else if len(names) > 1 {
						network = "自动择优 · " + joined
					} else {
						network = joined
					}
				}
			}
		}
	}
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	if network == "" {
		network = "尚未加入公共网络"
	}
	usage, err := w.relayUsageFor(ctx, session.Account.ID, 1)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	var used int64
	if len(usage.History) != 0 {
		used = usage.History[0].Bytes()
	}
	total, err := w.todayTraffic(ctx, session.Account.ID, usage.Today, used)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "个人中心", View: "overview", Session: session,
		Data: overview{Username: accountName, Devices: len(list.Items), Online: online, Network: network,
			TodayTraffic: trafficAmount{Bytes: total, Reported: true}, RelayUsed: used, RelayLimit: usage.Effective.DailyBytes}})
}

func (w *Web) todayTraffic(ctx context.Context, account string, day, used int64) (int64, error) {
	rows, err := w.DB.QueryContext(ctx, `SELECT bytes,direct FROM public_derp_usage_daily WHERE account=?1 AND day=?2
 UNION ALL SELECT direct_bytes,0 FROM account_sessions WHERE account_id=?1 AND direct_bytes IS NOT NULL
 AND ended_at>=?2*86400 AND ended_at<(?2+1)*86400`, account, day)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var amount, direct int64
		if err := rows.Scan(&amount, &direct); err != nil {
			return 0, err
		}
		used = relay.SumUsage(used, relay.SumUsage(amount, direct))
	}
	return used, rows.Err()
}

func (w *Web) myDevices(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	if request.Method == http.MethodPost {
		uuid := collected(request, "uuid")
		var err error
		switch request.PostForm.Get("action") {
		case "rename":
			err = w.Devices.RenameForAccount(ctx, session.Account.ID, uuid, collected(request, "name"), w.ClientIP(request))
		case "remove":
			err = w.Devices.RevokeForAccount(ctx, session.Account.ID, uuid, w.ClientIP(request))
		case "approve-new", "deny-new":
			actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
			approve := request.PostForm.Get("action") == "approve-new"
			err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
				return w.DecideDeviceApproval(ctx, tx, actor, collected(request, "approvalID"), approve)
			})
		default:
			err = badInput("请选择设备操作")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, "/me/devices", http.StatusSeeOther)
		return
	}
	list, err := w.deviceList(ctx, session, devicePage{})
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	pending, err := w.DeviceApprovals(ctx, session.Account.ID)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	list.Approvals = pending.Approvals
	w.render(response, request, http.StatusOK, Page{Title: "我的设备", View: "devices", Session: session, Data: list})
}

type enrollmentPage struct {
	Link    string
	QR      template.URL
	Expires int64
	Code    string
	Pending *wire.PendingDevice
}

func (w *Web) enrollment(response http.ResponseWriter, request *http.Request, session *Session) {
	if session.EnterpriseOrg != "" {
		w.fail(response, request, session, localLoginRequired)
		return
	}
	ctx := request.Context()
	page := Page{Title: "添加设备", View: "enroll", Session: session}
	var data enrollmentPage
	if request.Method == http.MethodPost {
		var err error
		switch request.PostForm.Get("action") {
		case "link":
			var link wire.EnrollmentTokenResponse
			err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
				var err error
				link, err = w.IssueEnrollment(ctx, tx, session.Account.ID, "web")
				return err
			})
			if err == nil {
				data.Link, data.Expires = link.Link, link.ExpiresAt
				data.QR, err = qrImage(link.Link)
			}
		case "lookup":
			data.Code = collected(request, "code")
			var result wire.DeviceCodeInfoResponse
			result, err = w.DeviceCodeInfo(ctx, data.Code)
			if err == nil {
				data.Pending = &result.Device
			}
		case "allow", "deny":
			actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
			allow := request.PostForm.Get("action") == "allow"
			err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
				if _, err := w.Accounts.Active(ctx, tx, session.Account.ID); err != nil {
					return err
				}
				return w.ApproveDeviceCode(ctx, tx, actor, collected(request, "code"), allow)
			})
			if err == nil {
				if allow {
					page.Message = "已确认设备登录"
				} else {
					page.Message = "已拒绝设备登录"
				}
			}
		default:
			err = badInput("请选择设备操作")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
	}
	page.Data = data
	w.render(response, request, http.StatusOK, page)
}

type securityPage struct {
	Passkeys                                []passkeyItem
	PasskeysAvailable                       bool
	Enabled                                 bool
	Secret                                  string
	QR                                      template.URL
	Recovery                                []string
	Required, DeviceApproval, NewDeviceMail bool
	EnterpriseLinks                         bool
	Sessions                                []webSessionItem
}

func (w *Web) mySecurity(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	account, err := w.Accounts.Get(ctx, session.Account.ID)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	state := securityPage{Enabled: account.TOTPEnabled(), Required: settings.RequireTOTP(account.Role)}
	page := Page{Title: "账号安全", View: "security", Session: session}
	if request.Method == http.MethodPost {
		action := request.PostForm.Get("action")
		if session.SetupOnly && action != "enable-start" && action != "enable-confirm" {
			w.errorPage(response, request, session, http.StatusForbidden, "请先开启两步验证")
			return
		}
		switch action {
		case "passkey-start", "passkey-finish", "passkey-cancel":
			w.passkeyPost(response, request, session, passkeyOperation{})
			return
		case "revoke-passkey":
			err = w.revokePasskey(request, session)
			if err == nil {
				http.Redirect(response, request, "/me/security", http.StatusSeeOther)
				return
			}
		case "password":
			err = w.Accounts.ChangePassword(ctx, account.ID, request.PostForm.Get("current"), request.PostForm.Get("password"), w.ClientIP(request))
			if err == nil {
				setCookie(response, sessionCookie, "", -1)
				http.Redirect(response, request, "/login", http.StatusSeeOther)
				return
			}
		case "enable-start":
			if !state.Enabled {
				state.Secret, err = auth.NewTOTPSecret()
				if err == nil {
					state.QR, err = qrImage("otpauth://totp/" + url.PathEscape("QuietDesk:"+account.Username) + "?secret=" + state.Secret + "&issuer=QuietDesk")
				}
			}
		case "enable-confirm":
			state.Recovery, err = w.Accounts.EnableWebTOTP(ctx, account.ID, collected(request, "secret"), collected(request, "code"), session.digest)
			if err == nil {
				state.Enabled = true
				session.SetupOnly = false
				page.Message = "两步验证已开启"
			}
		case "disable":
			err = w.Accounts.DisableTOTP(ctx, account.ID, collected(request, "code"))
			if err == nil {
				state.Enabled = false
				page.Message = "两步验证已关闭"
			}
		case "security-preferences":
			approval := request.PostForm.Has("deviceApproval")
			err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `UPDATE accounts SET device_approval_required=?,new_device_mail=?
					WHERE id=? AND status='active'`, approval, request.PostForm.Has("newDeviceMail"), account.ID)
				if err == nil && !approval {
					_, err = tx.ExecContext(ctx, `DELETE FROM device_approvals WHERE account_id=?`, account.ID)
				}
				return err
			})
			if err == nil {
				page.Message = "偏好已保存"
			}
		case "revoke-web", "revoke-all-web":
			var current bool
			current, err = w.revokeWebSessions(request, session, collected(request, "webSession"), action == "revoke-all-web")
			if err == nil {
				if current {
					setCookie(response, sessionCookie, "", -1)
					http.Redirect(response, request, "/login", http.StatusSeeOther)
					return
				}
				page.Message = "网页会话已退出"
			}
		default:
			err = badInput("请选择安全操作")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
	}
	if !session.SetupOnly {
		err = w.DB.QueryRowContext(ctx, `SELECT device_approval_required,new_device_mail,
			EXISTS(SELECT 1 FROM oidc_links WHERE account_id=accounts.id) FROM accounts WHERE id=?`, account.ID).
			Scan(&state.DeviceApproval, &state.NewDeviceMail, &state.EnterpriseLinks)
		state.EnterpriseLinks = state.EnterpriseLinks || (account.Role == "user" && len(w.OIDC.List()) > 0)
		if err == nil {
			state.Sessions, err = w.securitySessions(ctx, session)
		}
		if err == nil && w.passkeys != nil {
			var user passkeyUser
			user, err = w.passkeyUser(ctx, w.DB, session)
			state.Passkeys = user.items
			state.PasskeysAvailable = true
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
	}
	page.Data = state
	w.render(response, request, http.StatusOK, page)
}

func normalDeviceQuery(query string) string {
	if id, err := wire.ParseNID(query); err == nil {
		return strconv.Itoa(id)
	}
	return query
}
