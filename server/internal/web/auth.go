package web

import (
	"database/sql"
	"errors"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/oidclogin"
	"quietdesk/server/internal/store"
)

type authForm struct {
	Providers    []*oidclogin.Provider
	Mode         string
	Origin       string
	Registration string
	Email        string
	Username     string
	Challenge    *wire.POWChallenge
}

func (w *Web) initialized(request *http.Request) (bool, error) {
	var exists bool
	err := w.DB.QueryRowContext(request.Context(), `SELECT EXISTS(SELECT 1 FROM accounts WHERE role='superadmin')`).Scan(&exists)
	return exists, err
}

func (w *Web) home(response http.ResponseWriter, request *http.Request, _ *Session) {
	session, err := w.session(request)
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	if session != nil {
		http.Redirect(response, request, "/me", http.StatusSeeOther)
		return
	}
	initialized, err := w.initialized(request)
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	if !initialized {
		http.Redirect(response, request, "/setup", http.StatusSeeOther)
		return
	}
	http.Redirect(response, request, "/login", http.StatusSeeOther)
}

func accountInput(request *http.Request) accounts.NewAccount {
	return accounts.NewAccount{Username: collected(request, "username"), Email: collected(request, "email"),
		DisplayName: collected(request, "displayName"), Password: request.PostForm.Get("password")}
}

func (w *Web) setup(response http.ResponseWriter, request *http.Request, _ *Session) {
	initialized, err := w.initialized(request)
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	if initialized {
		w.errorPage(response, request, nil, http.StatusNotFound, "初始化已完成")
		return
	}
	form := authForm{Mode: "setup", Origin: w.PublicURL}
	if request.Method == http.MethodGet {
		w.render(response, request, http.StatusOK, Page{Title: "初始化账号服务", View: "auth", Data: form})
		return
	}
	ctx := request.Context()
	form.Origin = collected(request, "origin")
	if !wire.ValidServerURL(form.Origin, true) {
		w.authError(response, request, form, badInput("请输入有效的 HTTPS 对外地址"))
		return
	}
	account, err := w.Accounts.CreateFirstAdmin(ctx, accountInput(request), form.Origin, w.ClientIP(request))
	if err != nil {
		w.authError(response, request, form, err)
		return
	}
	var token string
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		var err error
		token, err = w.issueSession(ctx, tx, request, account)
		return err
	})
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	if controlURL := collected(request, "controlURL"); controlURL != "" {
		instance := defaultInstance()
		instance.Name, instance.ControlURL, instance.ManagementURL = "公共网络", controlURL, collected(request, "managementURL")
		instance.APIKey = collected(request, "apiKey")
		saved, err := w.Lines.UpsertInstance(ctx, instance, false)
		if err != nil {
			setCookie(response, sessionCookie, token, int(sessionLifetime.Seconds()))
			w.render(response, request, http.StatusOK, Page{Title: "初始化已完成", View: "message", Message: "管理员和对外地址已保存。公共网络自检未通过，请在后台的公共网络页面继续设置。"})
			return
		}
		if err := w.audit.Write(ctx, w.DB, audit.Entry{ActorKind: "admin", ActorID: account.ID, Action: "admin.network.setup", Target: saved.ID, IP: w.ClientIP(request)}); err != nil {
			setCookie(response, sessionCookie, token, int(sessionLifetime.Seconds()))
			w.render(response, request, http.StatusOK, Page{Title: "初始化已完成", View: "message", Problem: "管理员和公共网络已保存。审计写入失败。"})
			return
		}
	}
	enter(response, request, token, "/admin")
}

func formProof(request *http.Request) *wire.POWSolution {
	id := request.PostForm.Get("pow-id")
	if id == "" {
		return nil
	}
	return &wire.POWSolution{ID: id, Nonce: request.PostForm.Get("pow-nonce")}
}

func (w *Web) authError(response http.ResponseWriter, request *http.Request, form authForm, err error) {
	if form.Mode == "login" {
		form.Providers = w.OIDC.List()
	}
	var failure auth.Failure
	if errors.As(err, &failure) {
		form.Challenge = failure.Response.Challenge
	}
	status, label := displayError(err)
	w.render(response, request, status, Page{Title: "账号服务", View: "auth", Data: form, Problem: label})
}

func (w *Web) login(response http.ResponseWriter, request *http.Request, _ *Session) {
	ctx := request.Context()
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	form := authForm{Providers: w.OIDC.List(), Mode: "login", Registration: settings.Registration, Username: collected(request, "username")}
	if request.Method == http.MethodGet {
		w.render(response, request, http.StatusOK, Page{Title: "登录", View: "auth", Data: form})
		return
	}
	grant, err := w.Accounts.BeginLogin(ctx, accounts.LoginAttempt{Username: form.Username, Password: request.PostForm.Get("password"),
		TOTP: collected(request, "totp"), POW: formProof(request), IP: w.ClientIP(request)})
	if err != nil {
		w.authError(response, request, form, err)
		return
	}
	var token string
	location := "/me"
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		account, err := w.Accounts.CompleteLogin(ctx, tx, grant)
		if err != nil {
			return err
		}
		only, err := w.setupOnly(ctx, tx, account)
		if err != nil {
			return err
		}
		if only {
			location = "/me/security"
		}
		token, err = w.issueSession(ctx, tx, request, account)
		return err
	})
	if err != nil {
		w.authError(response, request, form, w.Accounts.LoginFailed(ctx, grant, err))
		return
	}
	w.Accounts.LoginCommitted(grant)
	enter(response, request, token, location)
}

func (w *Web) register(response http.ResponseWriter, request *http.Request, _ *Session) {
	ctx := request.Context()
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	form := authForm{Mode: "register", Registration: settings.Registration, Email: collected(request, "email"), Username: collected(request, "username")}
	if form.Registration == wire.RegistrationClosed {
		w.errorPage(response, request, nil, http.StatusForbidden, "由管理员创建账号")
		return
	}
	if !w.Mail.Available() {
		w.errorPage(response, request, nil, http.StatusServiceUnavailable, "邮件服务未配置，注册暂不可用")
		return
	}
	if request.Method == http.MethodGet {
		w.render(response, request, http.StatusOK, Page{Title: "注册账号", View: "auth", Data: form})
		return
	}
	summary, err := w.Accounts.Register(ctx, accounts.Registration{NewAccount: accountInput(request), Invite: collected(request, "invite"), POW: formProof(request), IP: w.ClientIP(request)})
	if err != nil && summary.ID == "" {
		w.authError(response, request, form, err)
		return
	}
	form.Mode = "verify"
	page := Page{Title: "验证邮箱", View: "auth", Data: form, Message: "请查收验证邮件"}
	if err != nil {
		page.Message = "账号已登记"
		_, page.Problem = displayError(err)
	}
	w.render(response, request, http.StatusOK, page)
}

func (w *Web) verify(response http.ResponseWriter, request *http.Request, _ *Session) {
	form := authForm{Mode: "verify", Email: collected(request, "email")}
	if request.Method == http.MethodGet {
		w.render(response, request, http.StatusOK, Page{Title: "验证邮箱", View: "auth", Data: form})
		return
	}
	if err := w.Accounts.VerifyEmail(request.Context(), form.Email, collected(request, "code")); err != nil {
		w.authError(response, request, form, err)
		return
	}
	http.Redirect(response, request, "/login", http.StatusSeeOther)
}

func (w *Web) forgot(response http.ResponseWriter, request *http.Request, _ *Session) {
	form := authForm{Mode: "forgot", Email: collected(request, "email")}
	if request.Method == http.MethodGet {
		w.render(response, request, http.StatusOK, Page{Title: "找回密码", View: "auth", Data: form})
		return
	}
	if err := w.Accounts.RequestEmailCode(request.Context(), form.Email, mail.Reset, formProof(request), w.ClientIP(request)); err != nil {
		w.authError(response, request, form, err)
		return
	}
	form.Mode = "reset"
	w.render(response, request, http.StatusOK, Page{Title: "重置密码", View: "auth", Data: form, Message: "如果邮箱已关联账号并通过验证，验证码将发送到该邮箱。"})
}

func (w *Web) reset(response http.ResponseWriter, request *http.Request, _ *Session) {
	form := authForm{Mode: "reset", Email: collected(request, "email")}
	if request.Method == http.MethodGet {
		w.render(response, request, http.StatusOK, Page{Title: "重置密码", View: "auth", Data: form})
		return
	}
	if err := w.Accounts.ResetPassword(request.Context(), form.Email, collected(request, "code"), request.PostForm.Get("password"), w.ClientIP(request)); err != nil {
		w.authError(response, request, form, err)
		return
	}
	http.Redirect(response, request, "/login", http.StatusSeeOther)
}

func (w *Web) webLink(response http.ResponseWriter, request *http.Request, _ *Session) {
	raw := request.PathValue("token")
	hash, err := auth.TokenDigest(raw)
	if err != nil {
		w.errorPage(response, request, nil, http.StatusGone, "登录链接无效或已过期")
		return
	}
	if request.Method == http.MethodGet {
		var valid bool
		err = w.DB.QueryRowContext(request.Context(), `SELECT EXISTS(SELECT 1 FROM web_links WHERE token_hash=? AND used_at IS NULL AND expires_at>?)`, hash, w.Clock.Now().Unix()).Scan(&valid)
		if err != nil {
			w.fail(response, request, nil, err)
			return
		}
		if !valid {
			w.errorPage(response, request, nil, http.StatusGone, "登录链接无效或已过期")
			return
		}
		w.render(response, request, http.StatusOK, Page{Title: "进入个人中心", View: "link", Data: "/link/" + raw})
		return
	}
	ctx := request.Context()
	var token string
	location := "/me"
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		var id string
		now := w.Clock.Now().Unix()
		err := tx.QueryRowContext(ctx, `UPDATE web_links SET used_at=? WHERE token_hash=? AND used_at IS NULL AND expires_at>? RETURNING account_id`, now, hash, now).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeTokenInvalid, "登录链接无效或已过期")
		}
		if err != nil {
			return err
		}
		account, err := w.Accounts.Active(ctx, tx, id)
		if err != nil {
			return err
		}
		only, err := w.setupOnly(ctx, tx, account)
		if err != nil {
			return err
		}
		if only {
			location = "/me/security"
		}
		token, err = w.issueSession(ctx, tx, request, account)
		return err
	})
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	enter(response, request, token, location)
}
