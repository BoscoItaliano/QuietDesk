package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

const organizationHome = "/me/organizations"

type organizationView struct {
	PasskeysAvailable                                bool
	IdleTarget, IdleViewer, IdleGrant, IdleChallenge string
	wire.OrganizationPage
	View                        string
	Actor                       string
	MoveTarget                  string
	InviteCode                  string
	DeploymentInviteID          string
	DeploymentOrganization      string
	DeploymentGroup             string
	Back                        string
	NextURL                     string
	Activity                    *activityView
	Access                      *organizations.AccessPage
	DelegationNext, RequestNext string
	Health                      *healthView
	Updates                     *updateView
}

func organizationURL(id, view, after, machine string) string {
	if id == "" && after == "" {
		return organizationHome
	}
	query := url.Values{}
	if view != "" {
		query.Set("view", view)
	}
	if after != "" {
		query.Set("after", after)
	}
	if machine != "" {
		query.Set("machine", machine)
	}
	path := organizationHome
	if id != "" {
		path += "/" + id
	}
	return path + "?" + query.Encode()
}

func (w *Web) organizationPage(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	query := request.URL.Query()
	org := request.PathValue("organization")
	if session.EnterpriseOrg != "" && org != "" && org != session.EnterpriseOrg {
		w.errorPage(response, request, session, http.StatusNotFound, "没有找到对应记录")
		return
	}
	view := query.Get("view")
	if org == "" {
		view = "organizations"
	} else if view == "" {
		view = "machines"
	}
	actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
	if view == "updates" {
		w.organizationUpdates(response, request, session, org, actor)
		return
	}
	if view == "health" {
		w.organizationHealth(response, request, session, org, query.Get("machine"), actor)
		return
	}
	data := organizationView{View: view, Actor: actor.AccountID, Back: organizationURL(org, view, "", "")}
	if view == "access" && org != "" {
		w.organizationAccess(response, request, session, actor, org, data)
		return
	}
	if request.Method == http.MethodPost {
		req := wire.OrganizationWriteRequest{OrganizationID: org, MutationID: collected(request, "mutation"),
			Action: collected(request, "action"), TargetID: collected(request, "target"), Name: collected(request, "name"),
			GroupID: collected(request, "group"), Role: wire.OrganizationRole(collected(request, "role")),
			InviteCode: collected(request, "code")}
		if req.Action == "issue-deployment-invite" {
			req.MaxUses, _ = strconv.ParseInt(collected(request, "uses"), 10, 64)
			req.LifetimeMinutes, _ = strconv.ParseInt(collected(request, "minutes"), 10, 64)
		}
		if session.EnterpriseOrg != "" && (req.Action == "create" || req.Action == "accept") {
			w.fail(response, request, session, localLoginRequired)
			return
		}
		reply, err := w.Organizations.Write(ctx, actor, req)
		if err != nil {
			status, problem := displayError(err)
			if status == http.StatusNotFound {
				data.Back = organizationHome
			}
			w.render(response, request, status, Page{Title: "组织管理", View: "organizations", Session: session, Data: data, Problem: problem})
			return
		}
		switch req.Action {
		case "issue-deployment-invite":
			data.DeploymentInviteID, data.DeploymentOrganization, data.DeploymentGroup = reply.ID, org, req.GroupID
			data.Back = organizationURL(org, "deployment", "", "")
			fallthrough
		case "issue-invite":
			data.InviteCode = req.InviteCode
			w.render(response, request, http.StatusOK, Page{Title: "组织邀请码", View: "organizations", Session: session, Data: data})
			return
		case "accept", "create":
			data.Back = organizationURL(reply.ID, "machines", "", "")
		case "leave":
			data.Back = organizationHome
		case "move-machine":
			data.Back = organizationURL(org, "machines", "", "")
		}
		redirect, err := url.Parse(data.Back)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		values := redirect.Query()
		values.Set("saved", "1")
		redirect.RawQuery = values.Encode()
		http.Redirect(response, request, redirect.String(), http.StatusSeeOther)
		return
	}
	page, err := w.Organizations.List(ctx, actor, wire.OrganizationListRequest{OrganizationID: org, View: view, After: query.Get("after")})
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	if session.EnterpriseOrg != "" && org == "" {
		page.Entries = slices.DeleteFunc(page.Entries, func(entry wire.OrganizationListEntry) bool {
			return entry.ID != session.EnterpriseOrg
		})
	}
	data.OrganizationPage = page
	machine := query.Get("machine")
	if view == "groups" && page.Organization.Role.Manages() && wire.ValidDeviceUUID(machine) {
		data.MoveTarget = machine
	}
	if page.Next != "" {
		data.NextURL = organizationURL(org, view, page.Next, data.MoveTarget)
	}
	title, message := "我的组织", ""
	if page.Organization != nil {
		title = page.Organization.Name
	}
	if query.Get("saved") == "1" {
		message = "操作已保存"
	}
	w.render(response, request, http.StatusOK, Page{Title: title, View: "organizations", Session: session, Data: data, Message: message})
}
