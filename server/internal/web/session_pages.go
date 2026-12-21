package web

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
	"quietdesk/account/wire"
	"quietdesk/server/internal/sessions"
)

type resultOption struct {
	Value wire.SessionResult
	Label string
}

var sessionResults = []resultOption{
	{wire.SessionOK, "成功"}, {wire.SessionBadSecret, "验证码错误"}, {wire.SessionDenied, "已拒绝"},
	{wire.SessionLocked, "已锁定"}, {wire.SessionFailed, "失败"}, {wire.SessionTimeout, "超时"},
}

type sessionPage struct {
	Admin                           bool
	Pager                           pagination
	Kind, Account, Device, From, To string
	Result                          wire.SessionResult
	Results                         []resultOption
	Rows                            []sessionRow
}

func (p *sessionPage) paginate() {
	path := "/me/sessions"
	filters := url.Values{}
	if p.Admin {
		path = "/admin/sessions"
		filters = url.Values{"kind": {p.Kind}, "account": {p.Account}, "device": {p.Device}, "from": {p.From}, "to": {p.To}, "result": {string(p.Result)}}
	}
	p.Pager.finishLog(path, len(p.Rows), filters)
	p.Rows = p.Rows[:min(len(p.Rows), p.Pager.Size)]
}

type sessionRow struct {
	Traffic, TrafficTitle                                   string
	ID, Viewer, Host, Kind, Status, Result, Route, Duration string
	ViewerNID, HostNID                                      int
	Created, Ended                                          int64
	CanEnd                                                  bool
}

func (w *Web) sessionOperator(r *http.Request, s *Session) sessions.Operator {
	return sessions.Operator{AccountID: s.Account.ID, IP: w.ClientIP(r)}
}

func (w *Web) adminSessions(response http.ResponseWriter, request *http.Request, session *Session) {
	page := Page{Title: "连接会话", View: "sessions", Session: session}
	if request.Method == http.MethodPost {
		if request.PostForm.Get("action") != "end" {
			w.fail(response, request, session, badInput("请选择会话操作"))
			return
		}
		result, err := w.Sessions.EndByAdmin(request.Context(), w.sessionOperator(request, session), collected(request, "id"))
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		if result.PolicyPending {
			page.Problem = "会话已结束，公共网络策略更新尚未确认。"
		} else {
			page.Message = "会话已结束"
		}
	}
	w.renderSessions(response, request, page, true)
}

func (w *Web) mySessions(response http.ResponseWriter, request *http.Request, session *Session) {
	w.renderSessions(response, request, Page{Title: "我的连接记录", View: "sessions", Session: session}, false)
}

func sessionDate(raw string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	date, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return 0, badInput("请输入有效的日期范围（UTC）")
	}
	return date.Unix(), nil
}

func sessionResult(result wire.SessionResult) string {
	for _, option := range sessionResults {
		if option.Value == result {
			return option.Label
		}
	}
	return ""
}

func accountRoute(route string, viewer bool) string {
	if !viewer {
		switch route {
		case "lan":
			return "直连"
		case "line":
			return "组网线路"
		case "relay":
			return "中继"
		}
		return ""
	}
	switch route {
	case "lan":
		return "局域网直连"
	case "publicDirect":
		return "公网直连"
	case "relay":
		return "平台中继"
	}
	if id, ok := strings.CutPrefix(route, "line:"); ok && id != "" {
		if wire.IsPlatformLineID(id) {
			return "公共网络"
		}
		return "个人线路"
	}
	return ""
}

func (w *Web) renderSessions(response http.ResponseWriter, r *http.Request, page Page, admin bool) {
	ctx := r.Context()
	data := sessionPage{Admin: admin, Results: sessionResults}
	var owner string
	var device int
	var since, until int64
	if admin {
		query := r.URL.Query()
		data.Kind = query.Get("kind")
		if data.Kind != "" && data.Kind != "id" && data.Kind != "account" {
			w.fail(response, r, page.Session, badInput("请选择有效的连接类型"))
			return
		}
		data.Account = strings.TrimSpace(query.Get("account"))
		data.Device = strings.TrimSpace(query.Get("device"))
		data.From, data.To = query.Get("from"), query.Get("to")
		data.Result = wire.SessionResult(query.Get("result"))
		if len(data.Account) > 128 || data.Result != "" && sessionResult(data.Result) == "" {
			w.fail(response, r, page.Session, badInput("请输入有效的账号或结果筛选条件"))
			return
		}
		var err error
		if data.Device != "" {
			device, err = wire.ParseNID(data.Device)
			if err != nil {
				w.fail(response, r, page.Session, badInput("请输入 9 位设备 ID"))
				return
			}
		}
		since, err = sessionDate(data.From)
		if err != nil {
			w.fail(response, r, page.Session, err)
			return
		}
		until, err = sessionDate(data.To)
		if err != nil || data.To != "" && data.From != "" && since > until {
			w.fail(response, r, page.Session, badInput("请输入有效的日期范围（UTC）"))
			return
		}
		if data.To != "" {
			until += 86400
		}
	} else {
		owner = page.Session.Account.ID
	}
	data.Pager = pageRequest(r.URL.Query())
	now := w.Clock.Now().Unix()
	rows, err := w.DB.QueryContext(ctx, `WITH history AS (
		SELECT 'id' AS kind,id,viewer_account,host_account,viewer_device,host_device,viewer_nid,host_nid,
			state,result,ended_by,route,created_at,started_at,ended_at,expires_at,0 AS reported,NULL AS bytes,NULL AS direct_bytes
		FROM sessions WHERE state<>'preparing'
		UNION ALL
		SELECT 'account',a.id,a.account_id,a.account_id,a.viewer_device,a.host_device,NULL,NULL,
			'ended',a.result,'',a.route,a.started_at,a.started_at,a.ended_at,0,a.viewer_started_at IS NOT NULL,a.bytes,a.direct_bytes
		FROM account_sessions a
		)
		SELECT x.kind,x.reported,x.id,COALESCE(x.viewer_nid,vd.nid,0),COALESCE(x.host_nid,hd.nid,0),
		CASE WHEN ?='' THEN COALESCE(v.username,x.viewer_account) WHEN ?=x.viewer_account THEN COALESCE(vd.name,'本方设备') ELSE '对方设备' END,
		CASE WHEN ?='' THEN COALESCE(h.username,x.host_account) WHEN ?=x.host_account THEN COALESCE(hd.name,'本方设备') ELSE '对方设备' END,
		COALESCE(v.role,'user'),COALESCE(h.role,'user'),
		x.state,COALESCE(x.result,''),COALESCE(x.ended_by,''),x.route,x.created_at,COALESCE(x.started_at,0),COALESCE(x.ended_at,0),x.expires_at,x.bytes,x.direct_bytes
		FROM history x LEFT JOIN accounts v ON v.id=x.viewer_account LEFT JOIN accounts h ON h.id=x.host_account
		LEFT JOIN devices vd ON vd.uuid=x.viewer_device AND vd.account_id=x.viewer_account
		LEFT JOIN devices hd ON hd.uuid=x.host_device AND hd.account_id=x.host_account
		WHERE (?='' OR x.kind=?) AND (?='' OR x.viewer_account=? OR x.host_account=?)
		AND (?='' OR x.viewer_account=? OR x.host_account=? OR v.username=? OR h.username=?)
		AND (?=0 OR COALESCE(x.viewer_nid,vd.nid)=? OR COALESCE(x.host_nid,hd.nid)=?) AND (?='' OR x.created_at>=?) AND (?='' OR x.created_at<?)
		AND (?='' OR x.result=?) ORDER BY (x.state<>'ended' AND x.expires_at>?) DESC,x.created_at DESC,x.kind,x.id DESC LIMIT ? OFFSET ?`,
		owner, owner, owner, owner, data.Kind, data.Kind, owner, owner, owner, data.Account, data.Account, data.Account, data.Account, data.Account, device, device, device,
		data.From, since, data.To, until, data.Result, data.Result, now, data.Pager.Size+1, data.Pager.offset())
	if err != nil {
		w.fail(response, r, page.Session, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var row sessionRow
		var reported bool
		var total, direct sql.NullInt64
		var vrole, hrole, state, endedBy, route string
		var result wire.SessionResult
		var started, expires int64
		if err := rows.Scan(&row.Kind, &reported, &row.ID, &row.ViewerNID, &row.HostNID, &row.Viewer, &row.Host, &vrole, &hrole,
			&state, &result, &endedBy, &route, &row.Created, &started, &row.Ended, &expires, &total, &direct); err != nil {
			w.fail(response, r, page.Session, err)
			return
		}
		if total.Valid {
			row.Traffic = humanize.IBytes(uint64(total.Int64))
			row.TrafficTitle = fmt.Sprintf("共 %d 字节", total.Int64)
			if direct.Valid {
				row.TrafficTitle += fmt.Sprintf("，其中直连 %d 字节", direct.Int64)
			}
		}
		row.Result = sessionResult(result)
		switch {
		case state == "ended":
			row.Status = "已结束"
		case expires <= now:
			row.Status = "已超时，待清理"
		case state == "active":
			row.Status = "连接中"
		default:
			row.Status = "待连接"
		}
		if endedBy == "admin" {
			row.Result = "管理员结束"
		}
		if row.Kind == "account" {
			row.Kind = "同账号"
			row.Route = accountRoute(route, reported)
		} else {
			row.Kind = "设备 ID"
			switch route {
			case "line":
				row.Route = "公共网络"
			case "relay":
				row.Route = "平台中继"
			}
		}
		if started > 0 {
			ending := row.Ended
			if ending == 0 {
				ending = min(now, expires)
			}
			row.Duration = fmt.Sprintf("%d 秒", max(0, ending-started))
		}
		row.CanEnd = admin && state != "ended" && expires > now && (page.Session.Account.Role == "superadmin" || vrole == "user" && hrole == "user")
		data.Rows = append(data.Rows, row)
	}
	if err := rows.Err(); err != nil {
		w.fail(response, r, page.Session, err)
		return
	}
	data.paginate()
	page.Data = data
	w.render(response, r, http.StatusOK, page)
}
