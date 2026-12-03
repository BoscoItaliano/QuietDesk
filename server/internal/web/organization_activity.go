package web

import (
	"encoding/csv"
	"net/http"
	"net/url"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/organizations"
)

func (w *Web) mountOrganizationActivity(mux *http.ServeMux) {
	if w.Organizations == nil {
		return
	}
	path := organizationHome + "/{organization}/activity"
	w.protect(mux, "GET "+path, "user", w.organizationActivity)
	w.protect(mux, "POST "+path, "user", w.organizationActivity)
	w.protect(mux, "GET "+path+"/export", "user", w.organizationActivity)
	webhooks := organizationHome + "/{organization}/webhooks"
	w.protect(mux, "GET "+webhooks, "user", w.organizationWebhooks)
	w.protect(mux, "POST "+webhooks, "user", w.organizationWebhooks)
	api := wire.APIPrefix + "/organizations/{organization}/audit"
	mux.Handle("GET "+api, security(http.HandlerFunc(w.organizationAuditAPI)))
	mux.Handle("GET "+api+"/export", security(http.HandlerFunc(w.organizationAuditAPI)))
}

type activityView struct {
	Path, Next, Export, Webhooks string
	Filter                       organizations.AuditFilter
	Records                      []organizations.AuditRecord
	Tokens                       []organizations.ManagementToken
	Subscribed                   bool
	Secret                       string
}

func (w *Web) organizationActivity(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	org := request.PathValue("organization")
	if session.EnterpriseOrg != "" && org != session.EnterpriseOrg {
		w.errorPage(response, request, session, http.StatusNotFound, "没有找到对应记录")
		return
	}
	path := organizationHome + "/" + org + "/activity"
	principal := organizations.WebAuditPrincipal(session.Account.ID)
	f, err := w.Organizations.ParseAuditFilter(request.URL.Query())
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	fail := func(err error) { w.fail(response, request, session, err) }
	if request.URL.Path == path+"/export" {
		w.streamOrganizationAudit(response, request, org, principal, f, f.Limit, func() bool {
			current, err := w.session(request)
			return err == nil && current != nil && !current.SetupOnly && current.Account.ID == session.Account.ID
		}, fail)
		return
	}
	view := activityView{Path: path, Filter: f, Webhooks: organizationHome + "/" + org + "/webhooks"}
	if request.Method == http.MethodPost {
		actor := auth.Actor{AccountID: session.Account.ID}
		switch collected(request, "action") {
		case "issue":
			if session.EnterpriseOrg != "" {
				fail(localLoginRequired)
				return
			}
			hours, _ := strconv.Atoi(collected(request, "hours"))
			var token organizations.ManagementToken
			token, err = w.Organizations.IssueManagementToken(ctx, actor, org, collected(request, "scope"), hours)
			view.Secret = token.Secret
		case "notice-on", "notice-off":
			enabled := collected(request, "action") == "notice-on"
			_, err = w.Organizations.NoticeSubscription(ctx, org, actor.AccountID, &enabled)
			if err == nil {
				http.Redirect(response, request, path, http.StatusSeeOther)
				return
			}
		case "revoke":
			err = w.Organizations.RevokeManagementToken(ctx, actor, org, collected(request, "id"))
			if err == nil {
				http.Redirect(response, request, path, http.StatusSeeOther)
				return
			}
		default:
			err = auth.Reject(wire.CodeBadRequest, "操作无效")
		}
		if err != nil {
			fail(err)
			return
		}
	}
	page, err := w.Organizations.ReadAudit(ctx, principal, org, f)
	if err != nil {
		fail(err)
		return
	}
	view.Tokens, err = w.Organizations.ManagementTokens(ctx, auth.Actor{AccountID: session.Account.ID}, org)
	if err != nil {
		fail(err)
		return
	}
	view.Subscribed, err = w.Organizations.NoticeSubscription(ctx, org, session.Account.ID, nil)
	if err != nil {
		fail(err)
		return
	}
	view.Records = page.Records
	q := url.Values{"from": {strconv.FormatInt(f.From, 10)}, "until": {strconv.FormatInt(f.Until, 10)}}
	q.Set("limit", strconv.Itoa(f.Limit))
	if f.Before != 0 {
		q.Set("before", strconv.FormatInt(f.Before, 10))
	}
	view.Export = path + "/export?" + q.Encode()
	if page.Next != 0 {
		q.Set("before", strconv.FormatInt(page.Next, 10))
		view.Next = path + "?" + q.Encode()
	}
	w.render(response, request, http.StatusOK, Page{Title: "组织审计与管理令牌", View: "organizations", Session: session, Data: organizationView{Activity: &view}})
}

func (w *Web) organizationAuditAPI(response http.ResponseWriter, request *http.Request) {
	fail := func(err error) {
		if !auth.Reply(response, err) {
			httpx.Error(response, wire.CodeUnavailable, "服务暂不可用")
		}
	}
	org := request.PathValue("organization")
	scope := organizations.AuditRead
	export := request.URL.Path == wire.APIPrefix+"/organizations/"+org+"/audit/export"
	if export {
		scope = organizations.AuditExport
	}
	principal := w.Organizations.TokenAuditPrincipal(org, request.Header.Get("Authorization"), scope)
	f, err := w.Organizations.ParseAuditFilter(request.URL.Query())
	if err != nil {
		fail(err)
		return
	}
	if export {
		limit := organizations.AuditExportLimit
		if request.URL.Query().Get("limit") != "" {
			limit = f.Limit
		}
		w.streamOrganizationAudit(response, request, org, principal, f, limit, func() bool { return true }, fail)
		return
	}
	page, err := w.Organizations.ReadAudit(request.Context(), principal, org, f)
	if err != nil {
		fail(err)
		return
	}
	httpx.JSON(response, http.StatusOK, page)
}

// Flush only one record at a time and recheck authorization before fetching the next one.
func (w *Web) streamOrganizationAudit(response http.ResponseWriter, request *http.Request, org string, principal organizations.AuditPrincipal,
	f organizations.AuditFilter, maxRows int, sessionActive func() bool, fail func(error)) {
	f.Limit = 1
	page, err := w.Organizations.ReadAudit(request.Context(), principal, org, f)
	if err != nil {
		fail(err)
		return
	}
	h := response.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="organization-audit.csv"`)
	h.Set("X-Accel-Buffering", "no")
	h.Add("Trailer", "X-QuietDesk-Export-Status")
	h.Add("Trailer", "X-QuietDesk-Next")
	controller := http.NewResponseController(response)
	writer := csv.NewWriter(response)
	if err := writer.Write([]string{"id", "time", "actor_kind", "actor", "target", "action", "outcome", "correlation_id"}); err != nil {
		return
	}
	for count := 0; ; count++ {
		if len(page.Records) != 0 {
			if err := writer.Write(page.Records[0].CSV()); err != nil {
				return
			}
		}
		writer.Flush()
		if writer.Error() != nil {
			return
		}
		if err := controller.Flush(); err != nil {
			return
		}
		if page.Next == 0 {
			h.Set("X-QuietDesk-Export-Status", "complete")
			return
		}
		if count+1 == maxRows {
			h.Set("X-QuietDesk-Next", strconv.FormatInt(page.Next, 10))
			h.Set("X-QuietDesk-Export-Status", "page-limit")
			return
		}
		f.Before = page.Next
		if !sessionActive() {
			h.Set("X-QuietDesk-Export-Status", "interrupted")
			return
		}
		page, err = w.Organizations.ReadAudit(request.Context(), principal, org, f)
		if err != nil {
			h.Set("X-QuietDesk-Export-Status", "interrupted")
			return
		}
	}
}
