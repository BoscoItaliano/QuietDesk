package web

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

func (w *Web) organizationAccess(response http.ResponseWriter, request *http.Request, session *Session, actor auth.Actor, org string, data organizationView) {
	ctx := request.Context()
	if request.Method == http.MethodPost {
		var err error
		switch action := collected(request, "action"); action {
		case "require-host-access", "relax-host-access":
			err = w.Organizations.SetHostAccess(ctx, actor, org, action == "require-host-access")
		case "delegate":
			now := w.Clock.Now()
			start := now
			if raw := collected(request, "start"); raw != "" {
				start, err = time.Parse("2006-01-02T15:04", raw)
			}
			end, endErr := time.Parse("2006-01-02T15:04", collected(request, "end"))
			if err != nil || endErr != nil {
				err = auth.Reject(wire.CodeBadRequest, "请输入有效的 UTC 时间")
				break
			}
			err = w.Organizations.CreateDelegation(ctx, actor, org, organizations.Delegation{
				GroupID: collected(request, "group"), AccountID: collected(request, "account"),
				DeviceUUID: collected(request, "device"), Source: collected(request, "source"),
				StartsAt: start.Unix(), EndsAt: end.Unix(),
			})
		case "revoke-delegation":
			err = w.Organizations.RevokeDelegation(ctx, actor, org, collected(request, "delegation"))
		case "request":
			minutes, _ := strconv.ParseInt(collected(request, "minutes"), 10, 64)
			err = w.Organizations.RequestAccess(ctx, actor, org, collected(request, "delegation"), collected(request, "machine"), minutes)
		case "approved", "rejected", "revoked":
			err = w.Organizations.ReviewAccess(ctx, actor, org, collected(request, "approval"), action)
		default:
			err = auth.Reject(wire.CodeBadRequest, "无效的审批操作")
		}
		if err != nil {
			status, problem := displayError(err)
			w.render(response, request, status, Page{Title: "委派与审批", View: "organizations", Session: session, Data: data, Problem: problem})
			return
		}
		http.Redirect(response, request, data.Back+"&saved=1", http.StatusSeeOther)
		return
	}
	query := request.URL.Query()
	page, err := w.Organizations.ReadAccess(ctx, actor, org, query.Get("delegationsAfter"), query.Get("requestsAfter"))
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	data.Access = &page
	if page.Organization.Role == wire.OrganizationTechnician {
		devices, err := w.Organizations.List(ctx, actor, wire.OrganizationListRequest{
			OrganizationID: org, View: "team-devices", After: query.Get("after"),
		})
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		data.Entries = devices.Entries
		if devices.Next != "" {
			data.NextURL = organizationURL(org, "access", devices.Next, "")
		}
	}
	for key, cursor := range map[string]string{"delegationsAfter": page.DelegationNext, "requestsAfter": page.RequestNext} {
		if cursor == "" {
			continue
		}
		values := url.Values{"view": {"access"}}
		for _, field := range []string{"delegationsAfter", "requestsAfter"} {
			if value := query.Get(field); value != "" {
				values.Set(field, value)
			}
		}
		values.Set(key, cursor)
		next := organizationHome + "/" + org + "?" + values.Encode()
		if key == "delegationsAfter" {
			data.DelegationNext = next
		} else {
			data.RequestNext = next
		}
	}
	message := ""
	if query.Get("saved") == "1" {
		message = "操作已保存"
	}
	w.render(response, request, http.StatusOK, Page{Title: page.Organization.Name + " · 委派与审批", View: "organizations", Session: session, Data: data, Message: message})
}
