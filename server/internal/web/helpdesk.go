package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/sessions"
)

type deskView struct {
	sessions.DeskPage
	Base, Date, Zone, Next, Suffix                                          string
	Ticket                                                                  *sessions.DeskRow
	CanLink, CanClaim, CanTransfer, CanClose, CanCancel, CanReopen, CanRate bool
	ShareCode                                                               bool
	Location                                                                *time.Location
}

func (d deskView) DateTime(epoch int64) string {
	if epoch == 0 {
		return "—"
	}
	return time.Unix(epoch, 0).In(d.Location).Format("2006-01-02 15:04:05 MST")
}

func (d deskView) SessionState(state string) string {
	switch wire.AssistState(state) {
	case wire.AssistWaiting:
		return "等待领取邀请"
	case wire.AssistConfirmation:
		return "等待受助人确认"
	case wire.AssistApproved:
		return "已同意，等待连接"
	case wire.AssistActive:
		return "协助中"
	case wire.AssistDenied:
		return "受助人已拒绝"
	case wire.AssistRevoked:
		return "已撤销"
	case wire.AssistExpired:
		return "已过期"
	case wire.AssistEnded:
		return "已结束"
	}
	return state
}

func (w *Web) mountHelpdesk(mux *http.ServeMux) {
	for _, resource := range []string{"/helpdesk", "/helpdesk/{ticket}"} {
		for _, method := range []string{"GET", "POST"} {
			w.protect(mux, method+" "+organizationHome+"/{organization}"+resource, "user", w.helpdesk)
		}
	}
}

func (w *Web) helpdesk(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	org, id := request.PathValue("organization"), request.PathValue("ticket")
	if session.EnterpriseOrg != "" && session.EnterpriseOrg != org {
		w.errorPage(response, request, session, http.StatusNotFound, "没有找到对应记录")
		return
	}
	d := deskView{Base: organizationHome + "/" + org + "/helpdesk"}
	if request.Method == http.MethodPost {
		number := func(field string) int64 {
			n, _ := strconv.ParseInt(collected(request, field), 10, 64)
			return n
		}
		req := sessions.DeskChange{Action: collected(request, "action"), Mutation: collected(request, "mutation"),
			ID: id, Subject: collected(request, "subject"), Technician: collected(request, "technician"), Code: collected(request, "code"),
			Revision: number("revision"), SLAMinutes: number("sla"), Rating: number("rating")}
		actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
		result, err := w.Sessions.ChangeDesk(ctx, actor, org, req)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		dest := d.Base + "/" + result
		if req.Action == "transfer" {
			dest = d.Base
		}
		http.Redirect(response, request, dest, http.StatusSeeOther)
		return
	}

	query := request.URL.Query()
	d.Zone, d.Date = query.Get("tz"), query.Get("date")
	if d.Zone == "" {
		d.Zone = "UTC"
	}
	location, err := time.LoadLocation(d.Zone)
	if err != nil || strings.EqualFold(d.Zone, "local") {
		w.errorPage(response, request, session, http.StatusBadRequest, "请输入有效的 IANA 时区，例如 Asia/Shanghai")
		return
	}
	d.Location = location
	var from, until int64
	if d.Date != "" && id == "" {
		date, err := time.ParseInLocation(time.DateOnly, d.Date, location)
		if err != nil {
			w.errorPage(response, request, session, http.StatusBadRequest, "请输入有效的报表日期")
			return
		}
		from, until = date.Unix(), date.AddDate(0, 0, 1).Unix()
	}
	d.DeskPage, err = w.Sessions.ReadDesk(ctx, org, session.Account.ID, id, query.Get("after"), from, until)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	params := url.Values{"tz": {d.Zone}}
	if d.Date != "" {
		params.Set("date", d.Date)
	}
	d.Suffix = "?" + params.Encode()
	if d.Next != "" {
		params.Set("after", d.Next)
		d.Next = d.Base + "?" + params.Encode()
	}
	if id != "" {
		t := &d.Rows[0]
		d.Ticket = t
		r, a, m := t.Requester == session.Account.ID, t.Technician == session.Account.ID, d.Organization.Role.Manages()
		open := t.State == "open"
		d.CanClaim = open && t.Technician == ""
		d.CanTransfer = open && (a || m)
		d.CanClose = open && (a || r || m)
		d.CanCancel = open && (r || m)
		d.CanReopen = !open && (r || m)
		d.CanRate = t.State == "closed" && r && t.Rating == 0
		d.CanLink = open && r
		if d.CanLink && len(d.Attempts) > 0 {
			latest := wire.AssistState(d.Attempts[0].State)
			d.CanLink = !latest.Live()
			d.ShareCode = latest == wire.AssistWaiting && t.Technician != ""
		}
	}
	w.render(response, request, http.StatusOK, Page{Title: "组织服务台", View: "helpdesk", Session: session, Data: d})
}
