package web

import (
	"net/http"

	"quietdesk/server/internal/browserhost"
)

func (w *Web) browserTargets(response http.ResponseWriter, request *http.Request, session *Session) {
	service := browserhost.Service{DB: w.DB, Clock: w.Clock}
	locale := selectBrowserLocale(request)
	var data struct {
		Locale  browserLocale
		Targets []browserhost.Target
		Token   string
	}
	data.Locale = locale
	page := Page{Title: locale.Text("title"), View: "browser", Session: session, ContentLanguage: locale.Tag}
	if request.Method == http.MethodPost {
		token, err := service.Grant(request.Context(), session.Account.ID, session.digest,
			request.PostForm.Get("route"), w.ClientIP(request), request.PostForm.Get("action") == "revoke")
		if err != nil {
			status, _ := displayError(err)
			page.Problem = locale.grantError(err)
			page.Data = data
			w.render(response, request, status, page)
			return
		}
		if token == "" {
			http.Redirect(response, request, "/me/browser?lang="+locale.Choice, http.StatusSeeOther)
			return
		}
		data.Token = token
	} else {
		targets, err := service.Targets(request.Context(), session.Account.ID)
		if err != nil {
			status, _ := displayError(err)
			page.Problem = locale.Text("load_failed")
			page.Data = data
			w.render(response, request, status, page)
			return
		}
		data.Targets = targets
	}
	page.Data = data
	w.render(response, request, http.StatusOK, page)
}
