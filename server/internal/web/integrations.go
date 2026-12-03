package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/organizations"
)

func (w *Web) mountIntegrations(mux *http.ServeMux) {
	if w.Organizations == nil {
		return
	}
	console := organizationHome + "/{organization}/integrations"
	w.protect(mux, "GET "+console, "user", w.integrationConsole)
	w.protect(mux, "POST "+console, "user", w.integrationConsole)
	base := wire.APIPrefix + "/integrations/organizations/{organization}/devices/{device}"
	for _, route := range []struct{ pattern, operation string }{
		{"GET " + base, "device"},
		{"POST " + base + "/assistance", "create"},
		{"GET " + base + "/assistance/{id}", "status"},
		{"DELETE " + base + "/assistance/{id}", "revoke"},
	} {
		mux.Handle(route.pattern, security(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			w.integrationAPI(response, request, route.operation)
		})))
	}
}

func (w *Web) integrationAPI(response http.ResponseWriter, request *http.Request, operation string) {
	org, machine, id := request.PathValue("organization"), request.PathValue("device"), request.PathValue("id")
	header := request.Header.Get("Authorization")
	if request.URL.RawQuery != "" || !wire.ValidUUID(org) || !wire.ValidUUID(machine) ||
		((operation == "status" || operation == "revoke") && !wire.ValidUUID(id)) {
		httpx.Error(response, wire.CodeBadRequest, "集成请求格式无效")
		return
	}
	var value any
	var err error
	ctx := request.Context()
	switch operation {
	case "device":
		value, err = w.Organizations.ReadIntegrationDevice(ctx, org, machine, header)
	case "create":
		request.Body = http.MaxBytesReader(response, request.Body, 1024)
		body, readErr := httpx.ReadBody(request)
		var reason string
		decoder := json.NewDecoder(bytes.NewReader(body))
		if readErr != nil || !json.Valid(body) || !readIntegrationReason(decoder, &reason) {
			httpx.Error(response, wire.CodeBadRequest, "请求只接受 reason 字段")
			return
		}
		value, err = w.Organizations.CreateIntegrationRequest(ctx, org, machine, header, request.Header.Get("Idempotency-Key"), reason)
	case "status", "revoke":
		value, err = w.Organizations.IntegrationRequestStatus(ctx, org, machine, header, id, operation == "revoke")
	}
	if err != nil {
		if !auth.Reply(response, err) {
			httpx.Error(response, wire.CodeUnavailable, "服务暂不可用")
		}
		return
	}
	httpx.JSON(response, http.StatusOK, value)
}

func readIntegrationReason(decoder *json.Decoder, reason *string) bool {
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return false
	}
	field, err := decoder.Token()
	return err == nil && field == "reason" && decoder.Decode(reason) == nil && !decoder.More()
}

type integrationView struct {
	organizations.IntegrationConsole
	Path, Secret string
	CanIssue     bool
}

func (w *Web) integrationConsole(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	org, actor := request.PathValue("organization"), session.Account.ID
	if session.EnterpriseOrg != "" && session.EnterpriseOrg != org {
		w.errorPage(response, request, session, http.StatusNotFound, "没有找到对应记录")
		return
	}
	view := integrationView{Path: organizationHome + "/" + org + "/integrations"}
	if request.Method == http.MethodPost {
		action, id := collected(request, "action"), collected(request, "id")
		var err error
		switch action {
		case "issue", "revoke-key":
			if session.EnterpriseOrg != "" {
				w.fail(response, request, session, localLoginRequired)
				return
			}
			if action == "issue" {
				minutes, _ := strconv.Atoi(collected(request, "minutes"))
				key, issueErr := w.Organizations.IssueIntegrationKey(ctx, actor, org, collected(request, "device"), request.PostForm["scope"], minutes)
				view.Secret, err = key.Secret, issueErr
			} else {
				err = w.Organizations.RevokeIntegrationKey(ctx, actor, org, id)
			}
		case "approved", "rejected", "revoked":
			err = w.Organizations.ReviewIntegrationRequest(ctx, org, actor, id, action)
		default:
			err = auth.Reject(wire.CodeBadRequest, "操作无效")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		if action != "issue" {
			http.Redirect(response, request, view.Path, http.StatusSeeOther)
			return
		}
	}
	var err error
	view.IntegrationConsole, err = w.Organizations.ReadIntegrationConsole(ctx, org, actor)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	view.CanIssue = view.Manager && session.EnterpriseOrg == ""
	w.render(response, request, http.StatusOK, Page{Title: "产品集成", View: "organization-integrations", Session: session, Data: view})
}
