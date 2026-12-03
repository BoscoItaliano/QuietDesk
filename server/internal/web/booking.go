package web

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/sessions"
)

type bookingView struct {
	sessions.BookingPage
	Base, Date, Zone string
	Ticket           string
	Location         *time.Location
	Now              int64
}

func (d bookingView) Display(epoch int64) string {
	return time.Unix(epoch, 0).In(d.Location).Format("2006-01-02 15:04:05 -07:00")
}

func (d bookingView) ShiftTime(epoch int64, zone string) string {
	location, _ := sessions.BookingLocation(zone)
	return time.Unix(epoch, 0).In(location).Format("2006-01-02T15:04:05-07:00")
}

func (w *Web) mountBooking(mux *http.ServeMux) {
	for _, method := range []string{"GET", "POST"} {
		w.protect(mux, method+" "+organizationHome+"/{organization}/booking", "user", w.booking)
	}
}

func (w *Web) booking(response http.ResponseWriter, request *http.Request, session *Session) {
	org := request.PathValue("organization")
	if session.EnterpriseOrg != "" && org != session.EnterpriseOrg {
		w.errorPage(response, request, session, http.StatusNotFound, "没有找到对应记录")
		return
	}
	query := request.URL.Query()
	now := w.Clock.Now()
	d := bookingView{Base: organizationHome + "/" + org + "/booking", Date: query.Get("date"), Zone: query.Get("tz"),
		Ticket: query.Get("ticket"), Now: now.Unix()}
	if d.Zone == "" {
		d.Zone = "UTC"
	}
	loc, err := sessions.BookingLocation(d.Zone)
	if err != nil {
		w.errorPage(response, request, session, http.StatusBadRequest, "请输入有效的 IANA 时区，例如 Asia/Shanghai")
		return
	}
	d.Location = loc
	if d.Date == "" {
		d.Date = now.In(loc).Format(time.DateOnly)
	}
	day, err := time.ParseInLocation(time.DateOnly, d.Date, loc)
	if err != nil || day.Format(time.DateOnly) != d.Date {
		w.errorPage(response, request, session, http.StatusBadRequest, "请选择有效的排班日期")
		return
	}

	ctx := request.Context()
	if request.Method == http.MethodPost {
		revision, _ := strconv.ParseInt(collected(request, "revision"), 10, 64)
		capacity, _ := strconv.ParseInt(collected(request, "capacity"), 10, 64)
		req := sessions.BookingChange{Action: collected(request, "action"), Mutation: collected(request, "mutation"),
			ID: collected(request, "id"), Machine: collected(request, "machine"), Shift: collected(request, "shift"),
			Ticket: collected(request, "ticket"), Zone: collected(request, "zone"), Start: collected(request, "start"),
			End: collected(request, "end"), Revision: revision, Capacity: capacity}
		id, err := w.Sessions.ChangeBooking(ctx, auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}, org, req)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		dest := url.URL{Path: d.Base, RawQuery: url.Values{"date": {d.Date}, "tz": {d.Zone}}.Encode(), Fragment: id}
		if req.Start != "" {
			start, _ := time.Parse(time.RFC3339, req.Start)
			dest.RawQuery = url.Values{"date": {start.In(loc).Format(time.DateOnly)}, "tz": {d.Zone}}.Encode()
		}
		http.Redirect(response, request, dest.String(), http.StatusSeeOther)
		return
	}
	d.BookingPage, err = w.Sessions.ReadBookings(ctx, org, session.Account.ID, day.Unix(), day.AddDate(0, 0, 1).Unix())
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "排班与预约", View: "booking", Session: session, Data: d})
}
