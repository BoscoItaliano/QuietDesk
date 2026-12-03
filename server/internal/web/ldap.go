package web

import (
	"net/http"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/oidclogin"
)

func (w *Web) ldapStart(response http.ResponseWriter, request *http.Request, session *Session, sessionHash []byte, provider *oidclogin.Provider) {
	if w.HTTPS == nil || !w.HTTPS(request) {
		w.errorPage(response, request, session, http.StatusForbidden, "目录身份验证需要 HTTPS")
		return
	}
	if !request.PostForm.Has("directory_attempt") {
		w.render(response, request, http.StatusOK, Page{Title: "目录身份验证", View: "ldap-credentials", Session: session, Data: provider})
		return
	}
	ctx := request.Context()
	identity, err := provider.LDAPIdentity(ctx, collected(request, "directory_username"), request.PostForm.Get("directory_password"))
	if err != nil {
		w.render(response, request, http.StatusUnauthorized, Page{Title: "目录身份验证", View: "ldap-credentials",
			Session: session, Data: provider, Problem: "无法验证目录账号，请检查凭据和目录组权限"})
		return
	}
	verifier, err := auth.RandomToken()
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	digest, _ := auth.TokenDigest(verifier)
	flow := oidcFlow{provider.ID, provider.Organization, provider.Issuer, provider.ClientID, sessionHash}
	expires := w.Clock.Now().Add(oidclogin.Lifetime)
	if err := w.stageEnterpriseIdentity(ctx, w.DB, digest, flow, identity, expires.Unix()); err != nil {
		w.fail(response, request, session, err)
		return
	}
	setCookie(response, oidcCookie, verifier, int(oidclogin.Lifetime.Seconds()))
	location := "/oidc/confirm"
	if session != nil {
		location = "/me/oidc/confirm"
	}
	http.Redirect(response, request, location, http.StatusSeeOther)
}
