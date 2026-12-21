package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/retention"
	"quietdesk/server/internal/store"
)

type overview struct {
	TodayTraffic                 trafficAmount
	Day                          int64
	Admin                        bool
	Username, Network            string
	Devices, Online, Today       int
	Instances                    []lines.Instance
	Relays                       []relayRow
	TodaySessions, TodayFailures int
	RelayUsed, RelayLimit        int64
	Retention                    []retention.Status
}

func (o overview) RelayAmount() trafficAmount {
	return trafficAmount{Bytes: o.RelayUsed, Reported: true}
}

// OnlineRate is also the filled length of the gauge's 100-unit path.
func (o overview) OnlineRate() int {
	if o.Devices <= 0 {
		return 0
	}
	online := min(max(o.Online, 0), o.Devices)
	return int(math.Round(100 * float64(online) / float64(o.Devices)))
}

func (o overview) Offline() int {
	return max(0, o.Devices-o.Online)
}

// meterLevel grades one capacity bar by its own usage: full is "danger" and
// four fifths or more is "warn", the threshold lines.Instance.CapacityWarning uses.
func meterLevel(used, limit int) string {
	switch {
	case used >= limit:
		return "danger"
	case 5*used >= 4*limit:
		return "warn"
	}
	return ""
}

func (w *Web) admin(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	list, err := w.deviceList(ctx, session, devicePage{Admin: true})
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	now := w.Clock.Now().UTC().Truncate(24 * time.Hour)
	data := overview{Admin: true, Day: now.Unix(), Username: session.Account.Username, Devices: list.Total, Online: list.OnlineCount}
	if err = w.DB.QueryRowContext(ctx, `SELECT count(*) FROM audit WHERE at>=? AND action='auth.login'`, now.Unix()).Scan(&data.Today); err == nil {
		data.Instances, err = w.Lines.ListInstances(ctx)
	}
	if err == nil {
		err = w.DB.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM sessions WHERE created_at>=? AND state<>'preparing') + (SELECT count(*) FROM account_sessions WHERE started_at>=?),
			(SELECT count(*) FROM sessions WHERE ended_at>=? AND state='ended' AND result<>'ok' AND ended_by<>'admin') +
			(SELECT count(*) FROM account_sessions WHERE ended_at>=? AND result<>'ok')`,
			now.Unix(), now.Unix(), now.Unix(), now.Unix()).Scan(&data.TodaySessions, &data.TodayFailures)
	}
	if err == nil {
		data.Relays, err = w.relayRows(ctx, "", false)
	}
	if err == nil {
		data.Retention, err = retention.Last(ctx, w.DB)
	}
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "运营概览", View: "overview", Session: session, Data: data})
}

type accountItem struct {
	ID, Username, Email, Name, Role, Status string
	Devices                                 int
	Manageable                              bool
}

type accountsPage struct {
	Items               []accountItem
	Query, Role, Status string
	Super               bool
	Pager               pagination
}

func (p *accountsPage) paginate(total int) {
	p.Pager.finish("/admin/accounts", "个账号", total, url.Values{
		"q": {p.Query}, "role": {p.Role}, "status": {p.Status},
	})
}

func (w *Web) adminAccounts(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	super := session.Account.Role == "superadmin"
	if request.Method == http.MethodPost {
		role := collected(request, "role")
		if !super && role != "user" {
			w.errorPage(response, request, session, http.StatusForbidden, "没有权限创建管理员")
			return
		}
		ctx := audit.WithOperator(ctx, session.Account.ID, w.ClientIP(request))
		account, err := w.Accounts.CreateAccount(ctx, accountInput(request), role, w.ClientIP(request))
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, "/admin/accounts/"+account.ID, http.StatusSeeOther)
		return
	}
	query := request.URL.Query()
	data := accountsPage{Query: strings.TrimSpace(query.Get("q")), Super: super, Pager: pageRequest(query)}
	switch role := query.Get("role"); role {
	case "user", "admin", "superadmin":
		data.Role = role
	}
	switch status := query.Get("status"); status {
	case "active", "pending", "disabled":
		data.Status = status
	}
	const matching = ` FROM accounts a
		WHERE (?1='' OR instr(lower(a.username||' '||a.display_name||' '||COALESCE(a.email,'')),lower(?1))>0)
		AND (?2='' OR a.role=?2) AND (?3='' OR a.status=?3)`
	var total int
	if err := w.DB.QueryRowContext(ctx, "SELECT count(*)"+matching, data.Query, data.Role, data.Status).Scan(&total); err != nil {
		w.fail(response, request, session, err)
		return
	}
	data.paginate(total)
	rows, err := w.DB.QueryContext(ctx, `SELECT a.id,a.username,COALESCE(a.email,''),a.display_name,a.role,a.status,
		(SELECT count(*) FROM devices d WHERE d.account_id=a.id AND d.status='active')`+matching+
		` ORDER BY a.username LIMIT ?4 OFFSET ?5`, data.Query, data.Role, data.Status, data.Pager.Size, data.Pager.offset())
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var item accountItem
		if err := rows.Scan(&item.ID, &item.Username, &item.Email, &item.Name, &item.Role, &item.Status, &item.Devices); err != nil {
			w.fail(response, request, session, err)
			return
		}
		item.Manageable = super || item.Role == "user"
		data.Items = append(data.Items, item)
	}
	if err := rows.Err(); err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "账号管理", View: "accounts", Session: session, Data: data})
}

type accountPermissions struct {
	PlatformNetwork bool `json:"platformNetwork"`
	PersonalLines   bool `json:"personalLines"`
	IDConnectOut    bool `json:"idConnectOut"`
	IDConnectIn     bool `json:"idConnectIn"`
}

type accountPage struct {
	Item           accountItem
	Super          bool
	Limit          int
	Permissions    accountPermissions
	SuspendedUntil int64
	RelayUsage     accountRelayUsage
}

func (w *Web) adminAccount(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	id := request.PathValue("id")
	var item accountItem
	var raw string
	var limit int
	err := w.DB.QueryRowContext(ctx, `SELECT id,username,COALESCE(email,''),display_name,role,status,COALESCE(max_devices,?),perms_json FROM accounts WHERE id=?`, config.DefaultMaxDevices, id).
		Scan(&item.ID, &item.Username, &item.Email, &item.Name, &item.Role, &item.Status, &limit, &raw)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	super := session.Account.Role == "superadmin"
	if !super && item.Role != "user" {
		w.errorPage(response, request, session, http.StatusForbidden, "没有权限管理该账号")
		return
	}
	if request.Method == http.MethodPost {
		action := request.PostForm.Get("action")
		ctx := audit.WithOperator(ctx, session.Account.ID, w.ClientIP(request))
		switch action {
		case "disable", "enable":
			err = w.Accounts.SetDisabled(ctx, id, action == "disable", w.ClientIP(request))
		case "delete":
			err = w.Accounts.Delete(ctx, id, w.ClientIP(request))
		case "reset":
			err = w.Accounts.ResetByAdmin(ctx, item.Username, request.PostForm.Get("password"))
		case "details":
			err = w.updateAccount(request, session, item)
		case "clear-id-suspension":
			err = w.Sessions.ClearSuspension(ctx, w.sessionOperator(request, session), id)
		case "relay-usage":
			err = w.updateRelayUsage(ctx, request, session, item)
		default:
			err = badInput("请选择账号操作")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		path := "/admin/accounts/" + id
		if action == "delete" {
			path = "/admin/accounts"
		}
		http.Redirect(response, request, path, http.StatusSeeOther)
		return
	}
	permissions := accountPermissions{true, true, true, true}
	if err := json.Unmarshal([]byte(raw), &permissions); err != nil {
		w.fail(response, request, session, err)
		return
	}
	until, err := w.Sessions.SuspensionUntil(ctx, id)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	usage, err := w.relayUsageFor(ctx, id, 30)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "账号设置", View: "account", Session: session,
		Data: accountPage{Item: item, Super: super, Limit: limit, Permissions: permissions, SuspendedUntil: until, RelayUsage: usage}})
}

func (w *Web) updateAccount(request *http.Request, session *Session, item accountItem) error {
	ctx := request.Context()
	requestedRole := collected(request, "role")
	if !allows(requestedRole, "user") {
		return badInput("账号角色无效")
	}
	if requestedRole != item.Role && session.Account.Role != "superadmin" {
		return auth.Reject(wire.CodeNotAllowed, "没有权限更改此账号角色")
	}
	limit, err := inputNumber(request, "maxDevices", 1, 10000)
	if err != nil {
		return err
	}
	permissions := accountPermissions{request.PostForm.Has("platformNetwork"), request.PostForm.Has("personalLines"),
		request.PostForm.Has("idConnectOut"), request.PostForm.Has("idConnectIn")}
	encoded, err := json.Marshal(permissions)
	if err != nil {
		return err
	}
	var instances []string
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		var priorIn, priorOut, priorPersonal, priorPublic bool
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(perms_json,'$.idConnectIn'),1),
			COALESCE(json_extract(perms_json,'$.idConnectOut'),1), COALESCE(json_extract(perms_json,'$.personalLines'),1),
			COALESCE(json_extract(perms_json,'$.platformNetwork'),1)
			FROM accounts WHERE id=?`, item.ID).Scan(&priorIn, &priorOut, &priorPersonal, &priorPublic); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE accounts SET role=?,max_devices=?,perms_json=json_patch(perms_json,?),updated_at=? WHERE id=? AND role=?`,
			requestedRole, limit, string(encoded), w.Clock.Now().Unix(), item.ID, item.Role)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return badInput("账号已更新，请刷新页面后重试")
		}
		publicChanged := priorPublic != permissions.PlatformNetwork
		if publicChanged {
			instances, err = w.Lines.PlatformPermissionChanged(ctx, tx, item.ID, permissions.PlatformNetwork)
			if err != nil {
				return err
			}
		}
		if err := w.Lines.LinePermissionsChanged(ctx, tx, item.ID, priorPersonal != permissions.PersonalLines, publicChanged); err != nil {
			return err
		}
		if priorIn != permissions.IDConnectIn || priorOut != permissions.IDConnectOut {
			if err := w.Events.Publish(ctx, tx, events.Notification{AccountID: item.ID, Type: wire.EventPolicyChanged}); err != nil {
				return err
			}
		}
		return w.record(ctx, tx, session, request, "admin.account.settings", item.ID)
	})
	if err == nil && len(instances) > 0 {
		w.Sessions.SyncAccountPolicies(ctx, instances)
	}
	return err
}

func (w *Web) adminDevices(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	if request.Method == http.MethodPost {
		uuid := collected(request, "uuid")
		if request.PostForm.Get("action") != "remove" || !wire.ValidDeviceUUID(uuid) {
			w.fail(response, request, session, badInput("请选择有效设备"))
			return
		}
		var account, role string
		err := w.DB.QueryRowContext(ctx, `SELECT a.id,a.role FROM devices d JOIN accounts a ON a.id=d.account_id WHERE d.uuid=?`, uuid).Scan(&account, &role)
		if err == nil && session.Account.Role != "superadmin" && role != "user" {
			err = auth.Reject(wire.CodeNotAllowed, "没有权限管理该设备")
		}
		if err == nil {
			err = w.Devices.RevokeForAccount(audit.WithOperator(ctx, session.Account.ID, w.ClientIP(request)), account, uuid, w.ClientIP(request))
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, "/admin/devices", http.StatusSeeOther)
		return
	}
	query := request.URL.Query()
	filters := devicePage{
		Admin: true, Pager: pageRequest(query),
		Query: normalDeviceQuery(strings.TrimSpace(query.Get("q"))), Platform: query.Get("platform"),
		Version: strings.TrimSpace(query.Get("version")), Account: strings.TrimSpace(query.Get("account")),
	}
	switch online := query.Get("online"); online {
	case "yes", "no":
		filters.Online = online
	}
	list, err := w.deviceList(ctx, session, filters)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "设备管理", View: "devices", Session: session, Data: list})
}

type inviteItem struct {
	Note       string
	Uses, Used int
	Expires    int64
}
type invitePage struct {
	Items   []inviteItem
	NewCode string
}

func (w *Web) invites(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	var page invitePage
	if request.Method == http.MethodPost {
		uses, err := inputNumber(request, "uses", 1, 10000)
		var hours int
		if err == nil {
			hours, err = inputNumber(request, "hours", 1, 24*365)
		}
		if err == nil {
			page.NewCode, err = w.Accounts.CreateInvite(ctx, session.Account.ID, uses, w.Clock.Now().Add(time.Duration(hours)*time.Hour), collected(request, "note"))
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
	}
	rows, err := w.DB.QueryContext(ctx, `SELECT note,max_uses,used,expires_at FROM invites ORDER BY expires_at DESC LIMIT 250`)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var i inviteItem
		if err := rows.Scan(&i.Note, &i.Uses, &i.Used, &i.Expires); err != nil {
			w.fail(response, request, session, err)
			return
		}
		page.Items = append(page.Items, i)
	}
	if err := rows.Err(); err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "邀请码", View: "invites", Session: session, Data: page})
}

type auditItem struct {
	At                                      int64
	Kind, Actor, Action, Target, IP, Detail string
}

func (i auditItem) PrettyDetail() string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(i.Detail), "", "  "); err != nil {
		return i.Detail
	}
	return out.String()
}

type auditPage struct {
	Items                             []auditItem
	Query, Actor, Account, Device, IP string
	Pager                             pagination
}

func (p *auditPage) paginate() {
	p.Pager.finishLog("/admin/audit", len(p.Items), url.Values{
		"q": {p.Query}, "actor": {p.Actor}, "account": {p.Account}, "device": {p.Device}, "ip": {p.IP},
	})
	p.Items = p.Items[:min(len(p.Items), p.Pager.Size)]
}

func spreadsheetCell(value string) string {
	trimmed := strings.TrimLeft(value, " \r\n\t")
	if len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}

func (w *Web) auditPage(response http.ResponseWriter, request *http.Request, session *Session) {
	query := request.URL.Query()
	data := auditPage{Query: strings.TrimSpace(query.Get("q")), Actor: strings.TrimSpace(query.Get("actor")),
		Account: strings.TrimSpace(query.Get("account")), Device: strings.TrimSpace(query.Get("device")), IP: strings.TrimSpace(query.Get("ip"))}
	limit, offset := 10000, 0
	export := query.Get("format") == "csv"
	if !export {
		data.Pager = pageRequest(query)
		limit, offset = data.Pager.Size+1, data.Pager.offset()
	}
	rows, err := w.DB.QueryContext(request.Context(), `SELECT at,actor_kind,actor_id,action,target,ip,detail_json FROM audit
		WHERE (?1='' OR instr(action,?1)>0) AND (?2='' OR actor_id=?2)
		AND (?3='' OR account_id=?3 OR actor_id=?3 OR target=?3
			OR (action LIKE 'abuse.report.%' AND EXISTS(SELECT 1 FROM reports r WHERE r.id=audit.target
				AND (r.reporter_account=?3 OR r.target_account=?3))))
		AND (?4='' OR actor_id=?4 OR target=?4
			OR (action LIKE 'abuse.report.%' AND EXISTS(SELECT 1 FROM reports r WHERE r.id=audit.target
				AND (r.reporter_device=?4 OR r.target_device=?4))))
		AND (?5='' OR ip=?5 OR target=?5)
		ORDER BY at DESC,id DESC LIMIT ?6 OFFSET ?7`, data.Query, data.Actor, data.Account, data.Device, data.IP, limit, offset)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var i auditItem
		if err := rows.Scan(&i.At, &i.Kind, &i.Actor, &i.Action, &i.Target, &i.IP, &i.Detail); err != nil {
			w.fail(response, request, session, err)
			return
		}
		data.Items = append(data.Items, i)
	}
	if err := rows.Err(); err != nil {
		w.fail(response, request, session, err)
		return
	}
	if export {
		response.Header().Set("Content-Type", "text/csv; charset=utf-8")
		response.Header().Set("Content-Disposition", `attachment; filename="quietdesk-audit.csv"`)
		writer := csv.NewWriter(response)
		if err := writer.Write([]string{"at", "actorKind", "actor", "action", "target", "ip", "detail"}); err != nil {
			return
		}
		for _, i := range data.Items {
			if err := writer.Write([]string{strconv.FormatInt(i.At, 10), spreadsheetCell(i.Kind), spreadsheetCell(i.Actor), spreadsheetCell(i.Action), spreadsheetCell(i.Target), spreadsheetCell(i.IP), spreadsheetCell(i.Detail)}); err != nil {
				return
			}
		}
		writer.Flush()
		return
	}
	data.paginate()
	w.render(response, request, http.StatusOK, Page{Title: "审计记录", View: "audit", Session: session, Data: data})
}

func (w *Web) record(ctx context.Context, db store.DBTX, session *Session, request *http.Request, action, target string) error {
	return w.audit.Write(ctx, db, audit.Entry{ActorKind: "admin", ActorID: session.Account.ID, Action: action, Target: target, IP: w.ClientIP(request)})
}
