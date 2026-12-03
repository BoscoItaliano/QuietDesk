package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/store"
)

const maxPasskeys = 10
const passkeyTimeout = 2 * time.Minute

func newPasskeyRP(publicURL string) *webauthn.WebAuthn {
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	originHost := host
	if port := u.Port(); port != "" && port != "443" {
		originHost = net.JoinHostPort(host, port)
	}
	timeout := webauthn.TimeoutConfig{Timeout: passkeyTimeout}
	rp, _ := webauthn.New(&webauthn.Config{
		RPID: host, RPDisplayName: "QuietDesk", RPOrigins: []string{"https://" + originHost},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementPreferred, UserVerification: protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts:              webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
	return rp
}

type passkeyItem struct {
	ID, Label string
	Created   int64
}

type passkeyUser struct {
	wire.AccountSummary
	credentials []webauthn.Credential
	items       []passkeyItem
}

func (u passkeyUser) WebAuthnID() []byte                         { return []byte(u.ID) }
func (u passkeyUser) WebAuthnName() string                       { return u.Username }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.DisplayName }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func (w *Web) passkeyUser(ctx context.Context, db store.DBTX, session *Session) (passkeyUser, error) {
	user := passkeyUser{AccountSummary: session.Account}
	rows, err := db.QueryContext(ctx, `SELECT id,label,created_at,credential_json FROM account_passkeys
		WHERE account_id=? AND rp_id=? ORDER BY created_at,id`, user.ID, w.passkeys.Config.RPID)
	if err != nil {
		return user, err
	}
	defer rows.Close()
	for rows.Next() {
		var item passkeyItem
		var encoded []byte
		var credential webauthn.Credential
		if err := rows.Scan(&item.ID, &item.Label, &item.Created, &encoded); err != nil {
			return user, err
		}
		if err := json.Unmarshal(encoded, &credential); err != nil {
			return user, err
		}
		user.items = append(user.items, item)
		user.credentials = append(user.credentials, credential)
	}
	return user, rows.Err()
}

type passkeyChallenge struct {
	Protocol              webauthn.SessionData
	Origin, Label, Viewer string
	Desktop               organizations.DesktopBinding
	Generation, Expires   int64
}

type passkeyOperation struct {
	actor                    auth.Actor
	org, machine             string
	idleGrant, idleChallenge string
}

func passkeyRejected() error {
	return auth.Reject(wire.CodeDenied, "通行密钥验证失败或已过期，请重试")
}

func (w *Web) passkeyGeneration(ctx context.Context, db store.DBTX, session *Session) (int64, error) {
	var generation int64
	now := w.Clock.Now()
	err := db.QueryRowContext(ctx, `SELECT a.auth_generation FROM web_sessions s JOIN accounts a ON a.id=s.account_id
		WHERE s.id_hash=? AND a.id=? AND a.status='active' AND s.expires_at>? AND s.last_seen_at>?`,
		session.digest, session.Account.ID, now.Unix(), now.Add(-12*time.Hour).Unix()).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		err = passkeyRejected()
	}
	return generation, err
}

func (w *Web) passkeyStart(request *http.Request, session *Session, op passkeyOperation) (any, error) {
	ctx := request.Context()
	id, err := auth.RandomToken()
	if err != nil {
		return nil, err
	}
	var options any
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		generation, err := w.passkeyGeneration(ctx, tx, session)
		if err != nil {
			return err
		}
		user, err := w.passkeyUser(ctx, tx, session)
		if err != nil {
			return err
		}
		challenge := passkeyChallenge{Generation: generation, Expires: w.Clock.Now().Add(passkeyTimeout).Unix(),
			Origin: w.passkeys.Config.RPOrigins[0], Viewer: op.actor.DeviceUUID}
		var ceremony *webauthn.SessionData
		if op.org == "" {
			challenge.Label = strings.TrimSpace(collected(request, "passkeyLabel"))
			if challenge.Label == "" || !utf8.ValidString(challenge.Label) || utf8.RuneCountInString(challenge.Label) > 64 {
				return badInput("请输入 1–64 字符的通行密钥名称")
			}
			if len(user.credentials) >= maxPasskeys {
				return badInput("通行密钥已达上限，请先撤销旧密钥")
			}
			if err := w.Accounts.VerifyWebTOTP(ctx, tx, user.ID, session.digest, collected(request, "totp"), w.ClientIP(request)); err != nil {
				return err
			}
			options, ceremony, err = w.passkeys.BeginRegistration(user, webauthn.WithExclusions(
				webauthn.Credentials(user.credentials).CredentialDescriptors()))
		} else {
			challenge.Desktop, err = w.Organizations.BindDesktopVerification(ctx, tx, op.actor, op.org, op.machine, true, op.idleGrant, op.idleChallenge)
			if err != nil {
				return err
			}
			if len(user.credentials) == 0 {
				return badInput("请先在账号安全中登记通行密钥")
			}
			options, ceremony, err = w.passkeys.BeginLogin(user, webauthn.WithUserVerification(protocol.VerificationRequired))
		}
		if err != nil {
			return err
		}
		challenge.Protocol = *ceremony
		raw, err := json.Marshal(challenge)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO web_passkey_challenges(session_hash,id,data_json) VALUES(?,?,?)
			ON CONFLICT(session_hash) DO UPDATE SET id=excluded.id,data_json=excluded.data_json`, session.digest, id, string(raw))
		return err
	})
	return map[string]any{"id": id, "options": options}, err
}

func (w *Web) passkeyFinish(request *http.Request, session *Session, op passkeyOperation) error {
	ctx := request.Context()
	var raw []byte
	// Commit challenge consumption before checking the assertion. A rejected response or
	// a failed application transaction cannot make that challenge usable again.
	err := w.DB.QueryRowContext(ctx, `DELETE FROM web_passkey_challenges WHERE session_hash=? AND id=?
		RETURNING data_json`, session.digest, collected(request, "challengeID")).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return passkeyRejected()
	}
	if err != nil {
		return err
	}
	var challenge passkeyChallenge
	if err := json.Unmarshal(raw, &challenge); err != nil {
		return err
	}
	if challenge.Origin != w.passkeys.Config.RPOrigins[0] || challenge.Desktop.Organization != op.org ||
		challenge.Desktop.Machine != op.machine || challenge.Desktop.IdleGrant != op.idleGrant ||
		challenge.Desktop.IdleChallenge != op.idleChallenge || challenge.Viewer != op.actor.DeviceUUID {
		return passkeyRejected()
	}
	load := func(tx *sql.Tx) (passkeyUser, error) {
		generation, err := w.passkeyGeneration(ctx, tx, session)
		if err != nil {
			return passkeyUser{}, err
		}
		if w.Clock.Now().Unix() >= challenge.Expires || generation != challenge.Generation {
			return passkeyUser{}, passkeyRejected()
		}
		return w.passkeyUser(ctx, tx, session)
	}
	proof := []byte(collected(request, "credential"))
	if op.org == "" {
		parsed, err := protocol.ParseCredentialCreationResponseBytes(proof)
		if err != nil {
			return passkeyRejected()
		}
		return store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
			user, err := load(tx)
			if err != nil {
				return err
			}
			if len(user.items) >= maxPasskeys {
				return badInput("通行密钥已达上限，请先撤销旧密钥")
			}
			credential, err := w.passkeys.CreateCredential(user, challenge.Protocol, parsed)
			if err != nil {
				return passkeyRejected()
			}
			encoded, err := json.Marshal(credential)
			if err != nil {
				return err
			}
			id, err := auth.NewUUID()
			if err != nil {
				return err
			}
			var inserted string
			err = tx.QueryRowContext(ctx, `INSERT INTO account_passkeys(id,account_id,rp_id,credential_id,credential_json,label,created_at)
				VALUES(?,?,?,?,?,?,?) ON CONFLICT(rp_id,credential_id) DO NOTHING RETURNING id`,
				id, user.ID, w.passkeys.Config.RPID, credential.ID, string(encoded), challenge.Label, w.Clock.Now().Unix()).Scan(&inserted)
			if errors.Is(err, sql.ErrNoRows) {
				return badInput("此通行密钥已登记")
			}
			if err != nil {
				return err
			}
			return w.audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: user.ID, Action: "account.passkey.register", Target: id, IP: w.ClientIP(request)})
		})
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(proof)
	if err != nil {
		return passkeyRejected()
	}
	return w.Organizations.VerifyDesktop(ctx, op.actor, op.org, op.machine, session.digest, true, op.idleGrant, op.idleChallenge, func(tx *sql.Tx, binding organizations.DesktopBinding) (string, error) {
		if binding != challenge.Desktop {
			return "", passkeyRejected()
		}
		user, err := load(tx)
		if err != nil {
			return "", err
		}
		credential, err := w.passkeys.ValidateLogin(user, challenge.Protocol, parsed)
		if err != nil || credential.Authenticator.CloneWarning {
			return "", passkeyRejected()
		}
		encoded, err := json.Marshal(credential)
		if err != nil {
			return "", err
		}
		var id string
		err = tx.QueryRowContext(ctx, `UPDATE account_passkeys SET credential_json=?
			WHERE account_id=? AND rp_id=? AND credential_id=? RETURNING id`,
			string(encoded), user.ID, w.passkeys.Config.RPID, credential.ID).Scan(&id)
		return id, err
	})
}

func (w *Web) passkeyPost(response http.ResponseWriter, request *http.Request, session *Session, op passkeyOperation) {
	var result any = map[string]bool{"ok": true}
	var err error
	if w.passkeys == nil || request.Header.Get("Origin") != w.passkeys.Config.RPOrigins[0] {
		err = passkeyRejected()
	} else {
		switch collected(request, "action") {
		case "passkey-start":
			result, err = w.passkeyStart(request, session, op)
		case "passkey-finish":
			err = w.passkeyFinish(request, session, op)
		case "passkey-cancel":
			_, err = w.DB.ExecContext(request.Context(), "DELETE FROM web_passkey_challenges WHERE session_hash=? AND id=?",
				session.digest, collected(request, "challengeID"))
		}
	}
	response.Header().Set("Content-Type", "application/json")
	if err != nil {
		status, message := displayError(err)
		if status >= 500 {
			w.Logger.Error("passkey operation failed", "error", err)
		}
		response.WriteHeader(status)
		result = map[string]string{"error": message}
	}
	_ = json.NewEncoder(response).Encode(result)
}

func (w *Web) revokePasskey(request *http.Request, session *Session) error {
	ctx := request.Context()
	id := collected(request, "passkeyID")
	return store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		if err := w.Accounts.VerifyWebTOTP(ctx, tx, session.Account.ID, session.digest, collected(request, "totp"), w.ClientIP(request)); err != nil {
			return err
		}
		var removed string
		err := tx.QueryRowContext(ctx, `DELETE FROM account_passkeys WHERE id=? AND account_id=? RETURNING id`,
			id, session.Account.ID).Scan(&removed)
		if errors.Is(err, sql.ErrNoRows) {
			return badInput("未找到此账号的通行密钥")
		}
		if err != nil {
			return err
		}
		return w.audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: session.Account.ID, Action: "account.passkey.revoke", Target: id, IP: w.ClientIP(request)})
	})
}
