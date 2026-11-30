package web

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/abuse"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/relay"
	"quietdesk/server/internal/sessions"
	webassets "quietdesk/server/web"
)

const (
	sessionCookie = "__Host-qd-session"
	csrfCookie    = "__Host-qd-csrf"
	formLimit     = 64 * 1024
)

type Dependencies struct {
	DB                   *sql.DB
	Clock                clock.Clock
	Logger               *slog.Logger
	PublicURL            string
	ClientIP             func(*http.Request) string
	PublicLimit          func(*http.Request) error
	Abuse                *abuse.Service
	Accounts             *accounts.Service
	Devices              *devices.Service
	Presence             *presence.Service
	Lines                *lines.Service
	Relay                *relay.Service
	Sessions             *sessions.Service
	Mail                 *mail.Stored
	Events               events.Publisher
	IssueEnrollment      func(context.Context, *sql.Tx, string, string) (wire.EnrollmentTokenResponse, error)
	DeviceCodeInfo       func(context.Context, string) (wire.DeviceCodeInfoResponse, error)
	ApproveDeviceCode    func(context.Context, *sql.Tx, auth.Actor, string, bool) error
	DeviceApprovals      func(context.Context, string) (wire.DeviceApprovalsResponse, error)
	DecideDeviceApproval func(context.Context, *sql.Tx, auth.Actor, string, bool) error
}

type Web struct {
	Dependencies
	templates *template.Template
	audit     audit.Log
}

type Session struct {
	Account   wire.AccountSummary
	CSRF      string
	digest    []byte
	SetupOnly bool
}

type Page struct {
	Title   string
	View    string
	Session *Session
	CSRF    string
	Message string
	Problem string
	Data    any
}

var templates = template.Must(template.New("pages").Funcs(template.FuncMap{
	"listPlatforms": func() []string { return platforms },
	"formatDate":    func(seconds int64) string { return time.Unix(seconds, 0).UTC().Format("2006-01-02") },
	"formatTime": func(seconds int64) string {
		if seconds == 0 {
			return "—"
		}
		return time.Unix(seconds, 0).UTC().Format("2006-01-02 15:04 UTC")
	},
	"nid": func(id int) string { value, _ := wire.FormatNID(id); return value },
	"role": func(role string) string {
		switch role {
		case "superadmin":
			return "超级管理员"
		case "admin":
			return "管理员"
		default:
			return "普通用户"
		}
	},
}).ParseFS(webassets.FS, "templates/*.html"))

func Mount(mux *http.ServeMux, dependencies Dependencies, lifecycle context.Context) {
	w := &Web{Dependencies: dependencies, templates: templates, audit: audit.Log{Clock: dependencies.Clock}}
	files, err := fs.Sub(webassets.FS, "static")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /static/", security(http.StripPrefix("/static/", http.FileServerFS(files))))
	w.public(mux, "GET /{$}", w.home)
	w.public(mux, "GET /setup", w.setup)
	w.public(mux, "POST /setup", w.setup)
	w.public(mux, "GET /login", w.login)
	w.public(mux, "POST /login", w.login)
	w.public(mux, "GET /register", w.register)
	w.public(mux, "POST /register", w.register)
	w.public(mux, "GET /verify", w.verify)
	w.public(mux, "POST /verify", w.verify)
	w.public(mux, "GET /forgot", w.forgot)
	w.public(mux, "POST /forgot", w.forgot)
	w.public(mux, "GET /reset", w.reset)
	w.public(mux, "POST /reset", w.reset)
	w.public(mux, "GET /link/{token}", w.webLink)
	w.public(mux, "POST /link/{token}", w.webLink)
	w.protect(mux, "POST /logout", "user", w.logout)
	w.protect(mux, "GET /me", "user", w.me)
	w.protect(mux, "GET /me/devices", "user", w.myDevices)
	w.protect(mux, "POST /me/devices", "user", w.myDevices)
	w.protect(mux, "GET /me/enroll", "user", w.enrollment)
	w.protect(mux, "POST /me/enroll", "user", w.enrollment)
	w.protect(mux, "GET /me/security", "user", w.mySecurity)
	w.protect(mux, "POST /me/security", "user", w.mySecurity)
	w.protect(mux, "GET /me/sessions", "user", w.mySessions)
	w.protect(mux, "GET /me/lines", "user", w.myPersonalLines)
	w.protect(mux, "POST /me/lines", "user", w.myPersonalLines)
	w.protect(mux, "GET /admin", "admin", w.admin)
	w.protect(mux, "GET /admin/accounts", "admin", w.adminAccounts)
	w.protect(mux, "POST /admin/accounts", "admin", w.adminAccounts)
	w.protect(mux, "GET /admin/accounts/{id}", "admin", w.adminAccount)
	w.protect(mux, "POST /admin/accounts/{id}", "admin", w.adminAccount)
	w.protect(mux, "GET /admin/devices", "admin", w.adminDevices)
	w.protect(mux, "POST /admin/devices", "admin", w.adminDevices)
	w.protect(mux, "GET /admin/networks", "superadmin", w.networks)
	w.protect(mux, "POST /admin/networks", "superadmin", w.networks)
	w.protect(mux, "GET /admin/relays", "admin", w.relays)
	w.protect(mux, "POST /admin/relays", "superadmin", w.relays)
	w.protect(mux, "GET /admin/sessions", "admin", w.adminSessions)
	w.protect(mux, "POST /admin/sessions", "admin", w.adminSessions)
	w.protect(mux, "GET /admin/invites", "admin", w.invites)
	w.protect(mux, "POST /admin/invites", "admin", w.invites)
	w.protect(mux, "GET /admin/settings", "superadmin", w.settings)
	w.protect(mux, "POST /admin/settings", "superadmin", w.settings)
	w.protect(mux, "GET /admin/audit", "admin", w.auditPage)
	w.protect(mux, "GET /admin/abuse", "admin", w.abuse)
	w.protect(mux, "POST /admin/abuse", "admin", w.abuse)
	if lifecycle != nil {
		go w.prune(lifecycle)
	}
}

func security(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		header := response.Header()
		header.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Cache-Control", "no-store")
		handler.ServeHTTP(response, request)
	})
}

type pageHandler func(http.ResponseWriter, *http.Request, *Session)

func (w *Web) public(mux *http.ServeMux, pattern string, handler pageHandler) {
	mux.Handle(pattern, security(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost && !validForm(response, request, cookieValue(request, csrfCookie)) {
			w.errorPage(response, request, nil, http.StatusForbidden, "表单已失效，请刷新页面后重试")
			return
		}
		if w.PublicLimit != nil && request.URL.Path != "/" && request.URL.Path != "/setup" {
			if err := w.PublicLimit(request); err != nil {
				if request.URL.Path == "/login" && request.Method == http.MethodPost {
					settings, settingsErr := config.Read(request.Context(), w.DB)
					if settingsErr != nil {
						w.fail(response, request, nil, settingsErr)
						return
					}
					w.authError(response, request, authForm{Mode: "login", Registration: settings.Registration,
						Username: collected(request, "username")}, err)
				} else {
					w.fail(response, request, nil, err)
				}
				return
			}
		}
		handler(response, request, nil)
	})))
}

func (w *Web) protect(mux *http.ServeMux, pattern, role string, handler pageHandler) {
	mux.Handle(pattern, security(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		session, err := w.session(request)
		if err != nil {
			w.errorPage(response, request, nil, http.StatusServiceUnavailable, "暂时无法读取会话")
			return
		}
		if session == nil {
			http.Redirect(response, request, "/login", http.StatusSeeOther)
			return
		}
		if session.SetupOnly && request.URL.Path != "/me/security" && request.URL.Path != "/logout" {
			http.Redirect(response, request, "/me/security", http.StatusSeeOther)
			return
		}
		if !allows(session.Account.Role, role) {
			w.errorPage(response, request, session, http.StatusForbidden, "没有权限访问此页面")
			return
		}
		if request.Method == http.MethodPost && !validForm(response, request, session.CSRF) {
			w.errorPage(response, request, session, http.StatusForbidden, "表单已失效，请刷新页面后重试")
			return
		}
		handler(response, request, session)
	})))
}

func allows(role, minimum string) bool {
	switch minimum {
	case "user":
		return role == "user" || role == "admin" || role == "superadmin"
	case "admin":
		return role == "admin" || role == "superadmin"
	case "superadmin":
		return role == "superadmin"
	default:
		return false
	}
}

func (w *Web) render(response http.ResponseWriter, request *http.Request, status int, page Page) {
	if page.Session != nil {
		page.CSRF = page.Session.CSRF
	} else {
		page.CSRF = cookieValue(request, csrfCookie)
		if _, err := auth.TokenDigest(page.CSRF); err != nil {
			page.CSRF, err = auth.RandomToken()
			if err != nil {
				http.Error(response, "暂时无法加载页面", http.StatusServiceUnavailable)
				return
			}
			setCookie(response, csrfCookie, page.CSRF, 12*60*60)
		}
	}
	var rendered bytes.Buffer
	if err := w.templates.ExecuteTemplate(&rendered, "layout", page); err != nil {
		w.Logger.Error("cannot render account page", "view", page.View)
		http.Error(response, "暂时无法加载页面", http.StatusServiceUnavailable)
		return
	}
	response.Header().Set("Content-Type", "text/html; charset=utf-8")
	response.WriteHeader(status)
	_, _ = response.Write(rendered.Bytes())
}

func (w *Web) errorPage(response http.ResponseWriter, request *http.Request, session *Session, status int, problem string) {
	w.render(response, request, status, Page{Title: "操作提示", View: "message", Session: session, Problem: problem})
}

func displayError(err error) (int, string) {
	var failure auth.Failure
	if errors.As(err, &failure) {
		return failure.Response.Error.Code.HTTPStatus(), failure.Response.Error.Message
	}
	if errors.Is(err, sql.ErrNoRows) {
		return http.StatusNotFound, "没有找到对应记录"
	}
	return http.StatusServiceUnavailable, "暂时无法完成操作，请稍后重试"
}

func (w *Web) fail(response http.ResponseWriter, request *http.Request, session *Session, err error) {
	status, label := displayError(err)
	w.errorPage(response, request, session, status, label)
}

func badInput(message string) error { return auth.Reject(wire.CodeBadRequest, message) }

func inputNumber(request *http.Request, field string, minimum, maximum int) (int, error) {
	value, err := strconv.Atoi(request.PostForm.Get(field))
	if err != nil || value < minimum || value > maximum {
		return 0, badInput("请输入范围内的数值")
	}
	return value, nil
}

func (w *Web) prune(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		now := w.Clock.Now()
		settings, err := config.Read(ctx, w.DB)
		if err == nil {
			_, err = w.DB.ExecContext(ctx, `DELETE FROM audit WHERE at<?`, now.AddDate(0, 0, -settings.AuditDays).Unix())
		}
		if err == nil {
			_, err = w.DB.ExecContext(ctx, `DELETE FROM web_sessions WHERE expires_at<=? OR last_seen_at<=?`, now.Unix(), now.Add(-12*time.Hour).Unix())
		}
		if err != nil && ctx.Err() == nil {
			w.Logger.Error("cannot prune expired console data")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func collected(request *http.Request, key string) string {
	return strings.TrimSpace(request.PostForm.Get(key))
}
