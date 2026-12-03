package web

import (
	"database/sql"
	"errors"
	"mime"
	"net/http"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

func (w *Web) samlCallback(response http.ResponseWriter, request *http.Request) {
	ctx := request.Context()
	if w.PublicLimit != nil {
		if err := w.PublicLimit(request); err != nil {
			w.fail(response, request, nil, err)
			return
		}
	}
	provider := w.OIDC.Get(request.PathValue("provider"))
	media, _, _ := mime.ParseMediaType(request.Header.Get("Content-Type"))
	request.Body = http.MaxBytesReader(response, request.Body, 256<<10)
	if w.HTTPS == nil || !w.HTTPS(request) || provider == nil || provider.SAML == nil || media != "application/x-www-form-urlencoded" || request.ParseForm() != nil ||
		len(request.PostForm["RelayState"]) != 1 || len(request.PostForm["SAMLResponse"]) != 1 {
		w.fail(response, request, nil, invalidOIDC)
		return
	}
	state, err := auth.TokenDigest(request.PostForm.Get("RelayState"))
	if err != nil {
		w.fail(response, request, nil, invalidOIDC)
		return
	}
	var browserHash, sessionHash []byte
	var requestID string
	var expires int64
	now := w.Clock.Now().Unix()
	err = w.DB.QueryRowContext(ctx, `SELECT browser_hash, session_hash, nonce, expires_at FROM oidc_flows
		WHERE state_hash=? AND provider_id=? AND organization_id=? AND issuer=? AND client_id=? AND expires_at>?`,
		state, provider.ID, provider.Organization, provider.Issuer, provider.ClientID, now).
		Scan(&browserHash, &sessionHash, &requestID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		err = invalidOIDC
	}
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	identity, err := provider.SAMLIdentity(request.PostForm.Get("SAMLResponse"), requestID)
	if err != nil {
		w.fail(response, request, nil, invalidOIDC)
		return
	}
	location := "/oidc/confirm"
	if len(sessionHash) > 0 {
		location = "/me/oidc/confirm"
	}
	flow := oidcFlow{provider.ID, provider.Organization, provider.Issuer, provider.ClientID, sessionHash}
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		var consumed int
		err := tx.QueryRowContext(ctx, `DELETE FROM oidc_flows WHERE browser_hash=? AND state_hash=? AND expires_at>?
			RETURNING 1`, browserHash, state, w.Clock.Now().Unix()).Scan(&consumed)
		if errors.Is(err, sql.ErrNoRows) {
			return invalidOIDC
		}
		if err != nil {
			return err
		}
		return w.stageEnterpriseIdentity(ctx, tx, browserHash, flow, identity, expires)
	})
	if err != nil {
		w.fail(response, request, nil, err)
		return
	}
	// The cross-site POST does not need the browser cookie. The subsequent GET
	// and confirmation require the original flow cookie and, for linking, local session.
	http.Redirect(response, request, location, http.StatusSeeOther)
}
