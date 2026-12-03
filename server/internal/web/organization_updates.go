package web

import (
	"net/http"
	"strconv"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

type updateView struct {
	organizations.UpdatePage
	RequestID, Path, Back string
	Groups                []updateGroup
}

type updateGroup struct{ ID, Name string }

func (w *Web) organizationUpdates(response http.ResponseWriter, request *http.Request, session *Session, org string, actor auth.Actor) {
	path := organizationURL(org, "updates", "", "")
	ctx := request.Context()
	response.Header().Set("Cache-Control", "no-store")
	if request.Method == http.MethodPost {
		id := collected(request, "rollout")
		action := collected(request, "action")
		var err error
		if action == "approve" {
			start, startErr := time.Parse("2006-01-02T15:04", collected(request, "start"))
			end, endErr := time.Parse("2006-01-02T15:04", collected(request, "end"))
			if startErr != nil || endErr != nil || collected(request, "confirmed") != "yes" {
				w.fail(response, request, session, badInput("请填写 UTC 维护窗口并确认已核对软件包与恢复要求"))
				return
			}
			err = w.Organizations.PlanUpdate(ctx, actor, org, organizations.UpdatePlan{
				ID: id, Group: collected(request, "group"), Pilot: collected(request, "pilot"),
				Targets: request.PostForm["target"], StartsAt: start.Unix(), EndsAt: end.Unix(),
				Package: wire.ManagedUpdatePackage{Version: collected(request, "version"), SHA256: collected(request, "sha256"), Signer: collected(request, "signer")},
			})
		} else {
			wave, parseErr := strconv.Atoi(collected(request, "wave"))
			if parseErr != nil {
				w.fail(response, request, session, badInput("批次编号无效"))
				return
			}
			err = w.Organizations.ChangeUpdate(ctx, actor, org, id, action, wave)
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, path, http.StatusSeeOther)
		return
	}
	page, err := w.Organizations.Updates(ctx, actor, org)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	id, err := auth.NewUUID()
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	view := updateView{UpdatePage: page, RequestID: id, Path: path, Back: organizationURL(org, "machines", "", "")}
	seen := make(map[string]bool)
	for _, target := range page.Targets {
		if !seen[target.Group] {
			seen[target.Group] = true
			view.Groups = append(view.Groups, updateGroup{ID: target.Group, Name: target.GroupName})
		}
	}
	w.render(response, request, http.StatusOK, Page{Title: "受管更新", View: "organizations", Session: session,
		Data: organizationView{View: "updates", Updates: &view}})
}
