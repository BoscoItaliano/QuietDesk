package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/deploy"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/relay"
	"quietdesk/server/internal/store"
)

const nodeEnrollmentTTL = 15 * time.Minute

type nodeEnrollment struct {
	Kind, ID, Name, Address, Issuer string
}

func nodeEnrollmentInput(kind, id, name, address string) (nodeEnrollment, bool) {
	item := nodeEnrollment{Kind: kind, ID: id, Name: name, Address: address}
	if !wire.ValidDeviceName(name) || len(address) > 512 {
		return item, false
	}
	switch kind {
	case "headscale":
		item.ID = address
		return item, wire.ValidServerURL(address, false)
	case "relay":
		endpoint, err := url.Parse(address)
		if err != nil || endpoint.Scheme != "tls" || endpoint.User != nil || endpoint.Path != "" ||
			endpoint.ForceQuery || endpoint.RawQuery != "" || strings.Contains(address, "#") {
			return item, false
		}
		ip, err := netip.ParseAddr(endpoint.Hostname())
		port, portErr := strconv.ParseUint(endpoint.Port(), 10, 16)
		return item, wire.ValidRelayNodeID(id) && err == nil && ip.Zone() == "" && portErr == nil && port != 0
	default:
		return item, false
	}
}

func (w *Web) nodeEnrollmentOrigin(ctx context.Context) (string, error) {
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		return "", err
	}
	origin := settings.Origin(w.PublicURL)
	if !wire.ValidServerURL(origin, false) {
		return "", errors.New("HTTPS admin origin required")
	}
	return origin, nil
}

func (w *Web) mintNodeEnrollment(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	item, ok := nodeEnrollmentInput(request.PathValue("kind"), collected(request, "id"), collected(request, "name"), collected(request, "address"))
	if !ok {
		http.Error(response, "Invalid node enrollment settings", http.StatusBadRequest)
		return
	}
	origin, err := w.nodeEnrollmentOrigin(ctx)
	if err != nil {
		http.Error(response, "Configure a trusted HTTPS admin URL first", http.StatusServiceUnavailable)
		return
	}
	token, err := auth.RandomToken()
	if err != nil {
		http.Error(response, "Cannot issue enrollment ticket", http.StatusServiceUnavailable)
		return
	}
	digest, _ := auth.TokenDigest(token)
	now := w.Clock.Now()
	expires := now.Add(nodeEnrollmentTTL).Unix()
	err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM docker_node_enrollments WHERE expires_at<=?", now.Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO docker_node_enrollments(digest,kind,issuer,node_id,name,address,expires_at)
			VALUES(?,?,?,?,?,?,?)`, digest, item.Kind, session.Account.ID, item.ID, item.Name, item.Address, expires); err != nil {
			return err
		}
		return w.record(ctx, tx, session, request, "node.enrollment.mint", item.ID)
	})
	if err != nil {
		http.Error(response, "Cannot issue enrollment ticket", http.StatusServiceUnavailable)
		return
	}
	response.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(response).Encode(map[string]any{"ticket": token, "origin": origin, "expiresAt": expires,
		"command": item.command(origin, token, w.Relay.ServerID)})
}

func (item nodeEnrollment) command(origin, token, issuer string) string {
	quote := func(arg string) string { return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'" }
	args := []string{item.Kind, origin, item.Address}
	if item.Kind == "relay" {
		endpoint, _ := url.Parse(item.Address)
		args = append(args, item.ID, issuer, endpoint.Hostname(), endpoint.Port())
	}
	for i := range args {
		args[i] = quote(args[i])
	}
	return `(set +x; umask 077; f=$(mktemp) && trap 'rm -f "$f"' 0 && curl -q -fsS --proto '=https' --tlsv1.2 --max-time 30 -o "$f" ` +
		quote(origin+"/node-enrollment/install.sh") + ` && printf '%s\n' ` + quote(token) + ` | sh "$f" ` + strings.Join(args, " ") + ")"
}

func (w *Web) nodeInstaller(response http.ResponseWriter, _ *http.Request) {
	nodeAsset(response, deploy.NodeInstaller)
}

func (w *Web) nodeHeadscaleConfig(response http.ResponseWriter, _ *http.Request) {
	nodeAsset(response, deploy.HeadscaleConfig)
}

func (w *Web) nodeRelayKeys(response http.ResponseWriter, request *http.Request) {
	if w.PublicLimit != nil && w.PublicLimit(request) != nil {
		http.Error(response, "Too many requests", http.StatusTooManyRequests)
		return
	}
	keys, err := w.Relay.TicketKeys(request.Context())
	if err != nil || len(keys) == 0 {
		http.Error(response, "Relay public keys are unavailable", http.StatusServiceUnavailable)
		return
	}
	var content strings.Builder
	for _, key := range keys {
		fmt.Fprintf(&content, "%s %s\n", key.KID, key.Pub)
	}
	nodeAsset(response, content.String())
}

func nodeAsset(response http.ResponseWriter, content string) {
	response.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = response.Write([]byte(content))
}

func (w *Web) claimNodeEnrollment(ctx context.Context, request *http.Request, digest []byte, kind string) (nodeEnrollment, error) {
	var item nodeEnrollment
	item.Kind = kind
	err := store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `DELETE FROM docker_node_enrollments
			WHERE digest=? AND kind=? AND expires_at>? RETURNING issuer,node_id,name,address`,
			digest, kind, w.Clock.Now().Unix()).Scan(&item.Issuer, &item.ID, &item.Name, &item.Address)
		if err != nil {
			return err
		}
		return w.audit.Write(ctx, tx, audit.Entry{ActorKind: "admin", ActorID: item.Issuer,
			Action: "node.enrollment.redeem", Target: item.ID, IP: w.ClientIP(request)})
	})
	return item, err
}

func (w *Web) redeemNodeEnrollment(response http.ResponseWriter, request *http.Request) {
	if w.PublicLimit != nil && w.PublicLimit(request) != nil {
		http.Error(response, "Too many enrollment attempts", http.StatusTooManyRequests)
		return
	}
	request.Body = http.MaxBytesReader(response, request.Body, 4096)
	if !w.HTTPS(request) || request.ParseForm() != nil {
		http.Error(response, "Enrollment requires HTTPS and form data", http.StatusBadRequest)
		return
	}
	kind := request.PostForm.Get("kind")
	digest, err := auth.TokenDigest(request.PostForm.Get("ticket"))
	credential := strings.TrimSpace(request.PostForm.Get("credential"))
	if err != nil || (kind != "headscale" && kind != "relay") || credential == "" || len(credential) > 512 {
		http.Error(response, "Invalid enrollment request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 35*time.Second)
	defer cancel()
	item, err := w.claimNodeEnrollment(ctx, request, digest, kind)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(response, "Enrollment ticket is invalid, expired or used", http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(response, "Cannot redeem enrollment ticket", http.StatusServiceUnavailable)
		return
	}
	if item.Kind == "headscale" {
		cfg := defaultInstance()
		expiry := w.Clock.Now().Add(89 * 24 * time.Hour).Unix()
		cfg.Name, cfg.ControlURL, cfg.APIKey, cfg.APIKeyExpiresAt = item.Name, item.Address, credential, &expiry
		_, err = w.Lines.UpsertInstance(ctx, cfg, false)
	} else {
		err = w.Relay.Enroll(ctx, relay.Node{ID: item.ID, Name: item.Name, Address: item.Address, CertSHA256: &credential})
	}
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	auditCtx, stopAudit := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stopAudit()
	if auditErr := w.audit.Write(auditCtx, w.DB, audit.Entry{ActorKind: "admin", ActorID: item.Issuer,
		Action: "node.enrollment.result", Target: item.ID, IP: w.ClientIP(request), Outcome: outcome}); auditErr != nil {
		w.Logger.Error("cannot record node enrollment outcome")
	}
	if err != nil {
		http.Error(response, "Node did not pass enrollment; check connectivity, health and existing registration", http.StatusBadGateway)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}
