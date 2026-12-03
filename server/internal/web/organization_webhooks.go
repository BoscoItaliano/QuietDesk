package web

import (
	"net/http"
	"net/url"
	"strconv"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

type webhooksView struct {
	organizations.WebhookPage
	Path, Activity, Secret, Next string
	DeadOnly                     bool
}

func (w *Web) organizationWebhooks(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	org := request.PathValue("organization")
	if session.EnterpriseOrg != "" && org != session.EnterpriseOrg {
		w.errorPage(response, request, session, http.StatusNotFound, "没有找到对应记录")
		return
	}
	path := organizationHome + "/" + org + "/webhooks"
	view := webhooksView{Path: path, Activity: organizationHome + "/" + org + "/activity"}
	query := request.URL.Query()
	selected := query.Get("destination")
	view.DeadOnly = query.Get("state") == "dead"
	after, err := webhookCursor(query.Get("after"))
	if err != nil || after < 0 {
		w.errorPage(response, request, session, http.StatusBadRequest, "投递游标无效")
		return
	}
	if request.Method == http.MethodPost {
		req := organizations.WebhookChange{
			Action: collected(request, "action"), ID: collected(request, "id"),
			Endpoint: collected(request, "endpoint"), Scope: collected(request, "scope"), KeyID: collected(request, "kid"),
		}
		if req.Action == "replay" {
			auditID, auditErr := strconv.ParseInt(collected(request, "audit"), 10, 64)
			replays, replayErr := strconv.Atoi(collected(request, "replays"))
			if auditErr != nil || replayErr != nil || auditID <= 0 || replays < 0 {
				w.errorPage(response, request, session, http.StatusBadRequest, "投递记录无效")
				return
			}
			req.AuditID, req.Replays = auditID, replays
		}
		view.Secret, err = w.Organizations.ChangeWebhook(ctx, auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}, org, req)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		selected, after = req.ID, 0
		if view.Secret == "" {
			http.Redirect(response, request, path+"?destination="+url.QueryEscape(selected), http.StatusSeeOther)
			return
		}
	}
	view.WebhookPage, err = w.Organizations.Webhooks(ctx, session.Account.ID, org, selected, after, view.DeadOnly)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	if view.WebhookPage.Next != 0 {
		q := url.Values{"destination": {selected}, "after": {strconv.FormatInt(view.WebhookPage.Next, 10)}}
		if view.DeadOnly {
			q.Set("state", "dead")
		}
		view.Next = path + "?" + q.Encode()
	}
	w.render(response, request, http.StatusOK, Page{Title: "组织出站订阅", View: "organization-webhooks", Session: session, Data: view})
}

func webhookCursor(raw string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	return strconv.ParseInt(raw, 10, 64)
}
