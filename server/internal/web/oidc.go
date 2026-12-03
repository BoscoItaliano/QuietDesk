package web

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/oidclogin"
	"quietdesk/server/internal/scim"
	"quietdesk/server/internal/store"
)

const oidcCookie = "__Host-qd-oidc"
const oidcSettingsPath = "/me/oidc"

var localLoginRequired = auth.Reject(wire.CodeNotAllowed, "请使用本地密码登录后继续此操作")

var invalidOIDC = auth.Reject(wire.CodeInvalidCredentials, "企业登录无效或已过期，请重新开始")
var unavailableOIDC = auth.Reject(wire.CodeNotAllowed, "此企业身份无法登录。请使用本地账号登录并检查关联")

type oidcFlow struct {
	provider, org, issuer, clientID string
	sessionHash                     []byte
}

func (w *Web) oidcProvider(flow oidcFlow) *oidclogin.Provider {
	p := w.OIDC.Get(flow.provider)
	if p != nil && p.Organization == flow.org && p.Issuer == flow.issuer && p.ClientID == flow.clientID {
		return p
	}
	return nil
}

func eligibleOIDC(ctx context.Context, db store.DBTX, organization, account string) (bool, error) {
	var eligible bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM oidc_eligible_accounts
		WHERE organization_id=? AND account_id=?)`, organization, account).Scan(&eligible)
	return eligible, err
}

func (w *Web) oidcStart(response http.ResponseWriter, request *http.Request, session *Session) {
	provider := w.OIDC.Get(collected(request, "provider"))
	if provider == nil {
		w.fail(response, request, session, invalidOIDC)
		return
	}
	ctx := request.Context()
	if err := w.Accounts.LimitOIDCStart(ctx, w.ClientIP(request)); err != nil {
		w.fail(response, request, session, err)
		return
	}
	var sessionHash []byte
	if session != nil {
		eligible, err := eligibleOIDC(ctx, w.DB, provider.Organization, session.Account.ID)
		if err != nil || !eligible {
			if err == nil {
				err = unavailableOIDC
			}
			w.fail(response, request, session, err)
			return
		}
		sessionHash = session.digest
	}
	if provider.Protocol() == "ldap" {
		w.ldapStart(response, request, session, sessionHash, provider)
		return
	}
	verifier, err := auth.RandomToken()
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	state, err := auth.RandomToken()
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	nonce, err := auth.RandomToken()
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	var location string
	if provider.SAML != nil {
		nonce, location, err = provider.SAMLStart(state)
	} else {
		location, err = provider.Authorization(ctx, state, nonce, verifier)
	}
	if err != nil {
		w.errorPage(response, request, session, http.StatusServiceUnavailable, "身份提供方暂时不可用，请使用本地账号登录")
		return
	}
	browserHash, _ := auth.TokenDigest(verifier)
	stateHash, _ := auth.TokenDigest(state)
	_, err = w.DB.ExecContext(ctx, `INSERT INTO oidc_flows(browser_hash,state_hash,nonce,provider_id,organization_id,issuer,client_id,session_hash,expires_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, browserHash, stateHash, nonce, provider.ID, provider.Organization, provider.Issuer, provider.ClientID,
		sessionHash, w.Clock.Now().Add(oidclogin.Lifetime).Unix())
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	setCookie(response, oidcCookie, verifier, int(oidclogin.Lifetime.Seconds()))
	// A document link keeps the provider navigation outside the same-origin form submission.
	w.render(response, request, http.StatusOK, Page{Title: "前往身份提供方", View: "oidc-forward", Session: session,
		Data: struct{ Name, URL string }{Name: provider.Name, URL: location}})
}

func (w *Web) oidcCallback(response http.ResponseWriter, request *http.Request, _ *Session) {
	ctx := request.Context()
	params := request.URL.Query()
	verifier := cookieValue(request, oidcCookie)
	browserHash, browserErr := auth.TokenDigest(verifier)
	stateHash, stateErr := auth.TokenDigest(params.Get("state"))
	if browserErr != nil || stateErr != nil || len(params["state"]) != 1 {
		w.fail(response, request, nil, invalidOIDC)
		return
	}
	var flow oidcFlow
	var nonce string
	var expires int64
	err := w.DB.QueryRowContext(ctx, `DELETE FROM oidc_flows WHERE browser_hash=? AND state_hash=? AND provider_id=? AND expires_at>?
		RETURNING provider_id,organization_id,issuer,client_id,session_hash,nonce,expires_at`,
		browserHash, stateHash, request.PathValue("provider"), w.Clock.Now().Unix()).
		Scan(&flow.provider, &flow.org, &flow.issuer, &flow.clientID, &flow.sessionHash, &nonce, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		err = invalidOIDC
	}
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	setCookie(response, oidcCookie, "", -1)
	provider := w.oidcProvider(flow)
	code := params.Get("code")
	if provider == nil || provider.Protocol() != "oidc" || len(params["code"]) != 1 || code == "" || len(code) > 4096 || params.Has("error") ||
		(params.Has("iss") && (len(params["iss"]) != 1 || params.Get("iss") != flow.issuer)) {
		w.fail(response, request, nil, invalidOIDC)
		return
	}
	location := "/oidc/confirm"
	if len(flow.sessionHash) != 0 {
		session, err := w.session(request)
		if err != nil || session == nil || session.SetupOnly || !bytes.Equal(session.digest, flow.sessionHash) {
			w.fail(response, request, nil, invalidOIDC)
			return
		}
		location = "/me/oidc/confirm"
	}
	identity, err := provider.Exchange(ctx, code, nonce, verifier)
	if err != nil {
		w.fail(response, request, nil, invalidOIDC)
		return
	}
	pending, err := auth.RandomToken()
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	digest, _ := auth.TokenDigest(pending)
	if err := w.stageEnterpriseIdentity(ctx, w.DB, digest, flow, identity, expires); err != nil {
		w.fail(response, request, nil, err)
		return
	}
	setCookie(response, oidcCookie, pending, int(oidclogin.Lifetime.Seconds()))
	http.Redirect(response, request, location, http.StatusSeeOther)
}

func (w *Web) stageEnterpriseIdentity(ctx context.Context, db store.DBTX, digest []byte, flow oidcFlow, identity oidclogin.Identity, expires int64) error {
	var linkID sql.NullInt64
	if len(flow.sessionHash) == 0 {
		err := db.QueryRowContext(ctx, `SELECT l.id FROM oidc_links l JOIN oidc_eligible_accounts a
			USING(organization_id,account_id) WHERE l.organization_id=? AND l.issuer=? AND l.client_id=? AND l.subject=?`,
			flow.org, flow.issuer, flow.clientID, identity.Subject).Scan(&linkID)
		if errors.Is(err, sql.ErrNoRows) {
			return unavailableOIDC
		}
		if err != nil {
			return err
		}
	}
	_, err := db.ExecContext(ctx, `INSERT INTO oidc_pending(browser_hash,provider_id,organization_id,issuer,client_id,
		subject,acr,link_id,session_hash,expires_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		digest, flow.provider, flow.org, flow.issuer, flow.clientID, identity.Subject, identity.ACR, linkID, flow.sessionHash, expires)
	return err
}

type oidcConfirmation struct {
	Subject   string
	Name      string
	Link, MFA bool
	Challenge *wire.POWChallenge
}

type oidcPending struct {
	oidcFlow
	subject, acr string
	linkID       sql.NullInt64
}

func (w *Web) oidcConfirm(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	digest, err := auth.TokenDigest(cookieValue(request, oidcCookie))
	if err != nil {
		w.fail(response, request, session, invalidOIDC)
		return
	}
	var pending oidcPending
	err = w.DB.QueryRowContext(ctx, `SELECT provider_id,organization_id,issuer,client_id,session_hash,subject,acr,link_id
		FROM oidc_pending WHERE browser_hash=? AND expires_at>?`, digest, w.Clock.Now().Unix()).
		Scan(&pending.provider, &pending.org, &pending.issuer, &pending.clientID, &pending.sessionHash, &pending.subject, &pending.acr, &pending.linkID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = invalidOIDC
		}
		w.fail(response, request, session, err)
		return
	}
	provider := w.oidcProvider(pending.oidcFlow)
	if provider == nil || (session == nil && !pending.linkID.Valid) ||
		(session != nil && !bytes.Equal(session.digest, pending.sessionHash)) {
		w.fail(response, request, session, invalidOIDC)
		return
	}
	data := oidcConfirmation{Name: provider.Name, Link: session != nil, MFA: provider.TrustsACR(pending.acr)}
	page := Page{Title: "企业登录", View: "oidc-confirm", Session: session}
	if session != nil {
		page.Title = "确认关联企业账号"
		data.Subject = pending.subject
	}
	page.Data = data
	if request.Method == http.MethodGet {
		w.render(response, request, http.StatusOK, page)
		return
	}
	token, err := w.completeOIDC(request, session, provider.Protocol(), data.MFA, digest, pending)
	if err != nil {
		var failure auth.Failure
		if errors.As(err, &failure) {
			data.Challenge = failure.Response.Challenge
		}
		status, label := displayError(err)
		page.Data, page.Problem = data, label
		w.render(response, request, status, page)
		return
	}
	setCookie(response, oidcCookie, "", -1)
	if session != nil {
		http.Redirect(response, request, oidcSettingsPath, http.StatusSeeOther)
	} else {
		enter(response, request, token, "/me")
	}
}

func (w *Web) completeOIDC(request *http.Request, session *Session, protocol string, mfa bool, digest []byte, pending oidcPending) (string, error) {
	ctx := request.Context()
	attempt := accounts.LoginAttempt{IP: w.ClientIP(request), TOTP: collected(request, "totp"), POW: formProof(request)}
	var grant accounts.LoginGrant
	var err error
	if session != nil {
		attempt.Username, attempt.Password = session.Account.Username, request.PostForm.Get("password")
		grant, err = w.Accounts.BeginLogin(ctx, attempt)
		if err == nil && grant.Account().ID != session.Account.ID {
			return "", invalidOIDC
		}
	} else {
		var account string
		err = w.DB.QueryRowContext(ctx, `SELECT l.account_id FROM oidc_links l JOIN oidc_eligible_accounts a
			USING(organization_id,account_id) WHERE l.id=?`, pending.linkID.Int64).Scan(&account)
		if errors.Is(err, sql.ErrNoRows) {
			err = unavailableOIDC
		}
		if err == nil {
			grant, err = w.Accounts.BeginEnterpriseLogin(ctx, account, pending.org, protocol, mfa, attempt)
		}
	}
	if err != nil {
		return "", err
	}
	var token string
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		var consumed int
		err := tx.QueryRowContext(ctx, `DELETE FROM oidc_pending WHERE browser_hash=? AND expires_at>? RETURNING 1`,
			digest, w.Clock.Now().Unix()).Scan(&consumed)
		if errors.Is(err, sql.ErrNoRows) {
			return invalidOIDC
		}
		if err != nil {
			return err
		}
		eligible, err := eligibleOIDC(ctx, tx, pending.org, grant.Account().ID)
		if err != nil {
			return err
		}
		if !eligible {
			return unavailableOIDC
		}
		account, err := w.Accounts.CompleteLogin(ctx, tx, grant)
		if err != nil {
			return err
		}
		if session != nil {
			return w.linkOIDC(ctx, tx, account.ID, attempt.IP, protocol, pending)
		}
		token, err = w.issueSession(ctx, tx, request, account)
		if err != nil {
			return err
		}
		hash, _ := auth.TokenDigest(token)
		_, err = tx.ExecContext(ctx, `UPDATE web_sessions SET oidc_link_id=? WHERE id_hash=?`, pending.linkID.Int64, hash)
		return err
	})
	if err != nil {
		return "", w.Accounts.LoginFailed(ctx, grant, err)
	}
	w.Accounts.LoginCommitted(grant)
	return token, nil
}

func (w *Web) linkOIDC(ctx context.Context, tx *sql.Tx, account, ip, protocol string, pending oidcPending) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO oidc_links(organization_id,account_id,issuer,client_id,subject)
		VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, pending.org, account, pending.issuer, pending.clientID, pending.subject)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return auth.Reject(wire.CodeNotAllowed, "此提供方已有账号关联，请检查企业账号关联")
	}
	if protocol == "oidc" {
		if err := scim.BindOIDC(ctx, tx, pending.org, account, pending.issuer, pending.clientID, pending.subject); err != nil {
			if errors.Is(err, scim.ErrBinding) {
				return unavailableOIDC
			}
			return err
		}
	}
	return w.oidcAudit(ctx, tx, account, ip, pending.org, "auth."+protocol+".link")
}

type oidcLink struct {
	ID                   int64
	Issuer, Organization string
}

type oidcSettingsData struct {
	Providers []*oidclogin.Provider
	Links     []oidcLink
}

func (w *Web) oidcSettings(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	var data oidcSettingsData
	for _, provider := range w.OIDC.List() {
		eligible, err := eligibleOIDC(ctx, w.DB, provider.Organization, session.Account.ID)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		if eligible {
			data.Providers = append(data.Providers, provider)
		}
	}
	rows, err := w.DB.QueryContext(ctx, `SELECT l.id,l.issuer,o.name FROM oidc_links l
		JOIN organizations o ON o.id=l.organization_id WHERE l.account_id=? ORDER BY l.id`, session.Account.ID)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var link oidcLink
		if err := rows.Scan(&link.ID, &link.Issuer, &link.Organization); err != nil {
			w.fail(response, request, session, err)
			return
		}
		data.Links = append(data.Links, link)
	}
	if err := rows.Err(); err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "企业账号关联", View: "oidc-settings", Session: session, Data: data})
}

func (w *Web) oidcUnlink(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	id, err := strconv.ParseInt(collected(request, "link"), 10, 64)
	if err != nil {
		w.fail(response, request, session, badInput("无效的企业账号关联"))
		return
	}
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		var organization, issuer string
		err := tx.QueryRowContext(ctx, `DELETE FROM oidc_links WHERE id=? AND account_id=? RETURNING organization_id,issuer`,
			id, session.Account.ID).Scan(&organization, &issuer)
		if err != nil {
			return err
		}
		protocol := oidclogin.ProtocolForIssuer(issuer)
		return w.oidcAudit(ctx, tx, session.Account.ID, w.ClientIP(request), organization, "auth."+protocol+".unlink")
	})
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	http.Redirect(response, request, oidcSettingsPath, http.StatusSeeOther)
}

func (w *Web) oidcAudit(ctx context.Context, tx *sql.Tx, account, ip, organization, action string) error {
	return w.audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: account, IP: ip,
		Action: action, OrganizationID: organization, Outcome: "ok", Target: account, OrganizationResource: account})
}
