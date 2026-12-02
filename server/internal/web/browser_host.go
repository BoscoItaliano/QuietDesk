package web

import (
	"net/http"

	"quietdesk/server/internal/browserhost"
)

func (w *Web) browserTargets(response http.ResponseWriter, request *http.Request, session *Session) {
	service := browserhost.Service{DB: w.DB, Clock: w.Clock}
	var data struct {
		Targets []browserhost.Target
		Token   string
	}
	var err error
	if request.Method == http.MethodPost {
		data.Token, err = service.Grant(request.Context(), session.Account.ID, session.digest,
			request.PostForm.Get("route"), w.ClientIP(request), request.PostForm.Get("action") == "revoke")
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		if data.Token == "" {
			http.Redirect(response, request, "/me/browser", http.StatusSeeOther)
			return
		}
	}
	data.Targets, err = service.Targets(request.Context(), session.Account.ID)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "浏览器接入", View: "browser", Session: session, Data: data})
}
