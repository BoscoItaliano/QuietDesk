package web

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

const sessionLifetime = 7 * 24 * time.Hour

func cookieValue(request *http.Request, name string) string {
	cookie, err := request.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func setCookie(response http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(response, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func validForm(response http.ResponseWriter, request *http.Request, expected string) bool {
	request.Body = http.MaxBytesReader(response, request.Body, formLimit)
	if err := request.ParseForm(); err != nil || len(expected) != 43 || len(request.PostForm["csrf"]) != 1 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(request.PostForm.Get("csrf")), []byte(expected)) == 1
}

func (w *Web) session(request *http.Request) (*Session, error) {
	hash, err := auth.TokenDigest(cookieValue(request, sessionCookie))
	if err != nil {
		return nil, nil
	}
	now := w.Clock.Now()
	var session Session
	var previous int64
	var linkID sql.NullInt64
	var organization, issuer, clientID sql.NullString
	var eligible bool
	err = w.DB.QueryRowContext(request.Context(), `SELECT a.id,a.username,a.display_name,a.role,s.csrf,s.last_seen_at,s.oidc_link_id,l.organization_id,l.issuer,l.client_id,
		EXISTS(SELECT 1 FROM oidc_eligible_accounts e WHERE e.account_id=a.id AND e.organization_id=l.organization_id)
		FROM web_sessions s JOIN accounts a ON a.id=s.account_id LEFT JOIN oidc_links l ON l.id=s.oidc_link_id WHERE s.id_hash=? AND a.status='active'
		AND s.expires_at>? AND s.last_seen_at>?`, hash, now.Unix(), now.Add(-12*time.Hour).Unix()).
		Scan(&session.Account.ID, &session.Account.Username, &session.Account.DisplayName, &session.Account.Role, &session.CSRF, &previous, &linkID, &organization, &issuer, &clientID, &eligible)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if linkID.Valid {
		active := false
		for _, provider := range w.OIDC.List() {
			if provider.Organization == organization.String && provider.Issuer == issuer.String && provider.ClientID == clientID.String {
				active = true
				break
			}
		}
		if !eligible || !active {
			return nil, nil
		}
		session.EnterpriseOrg = organization.String
	}
	if previous < now.Add(-time.Minute).Unix() {
		if _, err := w.DB.ExecContext(request.Context(), `UPDATE web_sessions SET last_seen_at=max(last_seen_at,?) WHERE id_hash=?`, now.Unix(), hash); err != nil {
			return nil, err
		}
	}
	session.SetupOnly, err = w.setupOnly(request.Context(), w.DB, session.Account)
	if err != nil {
		return nil, err
	}
	session.digest = hash
	return &session, nil
}

func (w *Web) issueSession(ctx context.Context, tx *sql.Tx, request *http.Request, account wire.AccountSummary) (string, error) {
	token, err := auth.RandomToken()
	if err != nil {
		return "", err
	}
	digest, err := auth.TokenDigest(token)
	if err != nil {
		return "", err
	}
	csrf, err := auth.RandomToken()
	if err != nil {
		return "", err
	}
	now := w.Clock.Now()
	userAgent := request.UserAgent()
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO web_sessions(id_hash,account_id,csrf,created_at,last_seen_at,expires_at,ip,user_agent)
		VALUES(?,?,?,?,?,?,?,?)`, digest, account.ID, csrf, now.Unix(), now.Unix(), now.Add(sessionLifetime).Unix(), w.ClientIP(request), userAgent)
	return token, err
}

func enter(response http.ResponseWriter, request *http.Request, token, location string) {
	setCookie(response, sessionCookie, token, int(sessionLifetime.Seconds()))
	http.Redirect(response, request, location, http.StatusSeeOther)
}

func (w *Web) logout(response http.ResponseWriter, request *http.Request, session *Session) {
	if _, err := w.revokeWebSessions(request, session, webSessionID(session.digest), false); err != nil {
		w.fail(response, request, session, err)
		return
	}
	setCookie(response, sessionCookie, "", -1)
	http.Redirect(response, request, "/login", http.StatusSeeOther)
}
