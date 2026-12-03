package web

import (
	"net/http"
	"strconv"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

type archiveView struct {
	AuditSourceURL string
	Path           string
	organizations.ArchivePage
	Excerpt *organizations.ArchiveExcerpt
}

func (archiveView) Time(epoch int64) string {
	return time.Unix(epoch, 0).UTC().Format("2006-01-02 15:04:05 MST")
}

func (w *Web) mountOrganizationArchive(mux *http.ServeMux) {
	if w.Organizations == nil {
		return
	}
	path := organizationHome + "/{organization}/archive"
	w.protect(mux, "GET "+path, "user", w.organizationArchive)
	w.protect(mux, "POST "+path, "user", w.organizationArchive)
	w.protect(mux, "GET "+path+"/{source}", "user", w.organizationArchive)
}

func (w *Web) organizationArchive(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	org := request.PathValue("organization")
	if session.EnterpriseOrg != "" && session.EnterpriseOrg != org {
		w.errorPage(response, request, session, http.StatusNotFound, "没有找到对应记录")
		return
	}
	view := archiveView{Path: organizationHome + "/" + org + "/archive"}
	account := session.Account.ID
	if request.Method == http.MethodPost {
		id, _ := strconv.ParseInt(collected(request, "source"), 10, 64)
		if err := w.Organizations.ChangeArchive(ctx, org, account, id, collected(request, "action"), collected(request, "ticket")); err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, view.Path, http.StatusSeeOther)
		return
	}
	if raw := request.PathValue("source"); raw != "" {
		source, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || source <= 0 {
			w.fail(response, request, session, auth.Reject(wire.CodeNotFound, "没有找到对应记录"))
			return
		}
		excerpt, err := w.Organizations.ReadArchive(ctx, org, account, source)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		view.Excerpt = &excerpt
		view.AuditSourceURL = organizationHome + "/" + org + "/activity?from=" +
			strconv.FormatInt(excerpt.At, 10) + "&until=" + strconv.FormatInt(excerpt.At+1, 10)
	} else {
		var err error
		view.ArchivePage, err = w.Organizations.ListArchive(ctx, org, account)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
	}
	w.render(response, request, http.StatusOK, Page{Title: "组织事件归档", View: "organization-archive", Session: session, Data: view})
}
