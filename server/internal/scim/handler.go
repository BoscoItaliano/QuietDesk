package scim

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	filter "github.com/scim2/filter-parser/v2"
	sqlite "modernc.org/sqlite"
	"modernc.org/sqlite/lib"
	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/store"
)

const prefix = "/scim/v2/"
const columns = "id,external_id,name,active,members,deleted,revision,account_id"
const scope = "organization_id=? AND kind=? AND issuer=? AND client_id=?"

type handler struct {
	config *Config
	db     *sql.DB
	audit  audit.Log
	proxy  httpx.ProxyPolicy
}

func Mount(mux *http.ServeMux, config *Config, db *sql.DB, log audit.Log, proxy httpx.ProxyPolicy) {
	if config == nil || len(config.tenants) == 0 {
		return
	}
	h := handler{config, db, log, proxy}
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" "+prefix+"{organization}/{kind}", h.serve)
	}
	for _, method := range []string{"GET", "PUT", "PATCH", "DELETE"} {
		mux.HandleFunc(method+" "+prefix+"{organization}/{kind}/{id}", h.serve)
	}
}

func (h handler) serve(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.Header().Set("Cache-Control", "no-store")
	if !h.proxy.HTTPS(req) {
		writeFault(w, fault{403, "", "HTTPS is required"})
		return
	}
	t, ok := h.config.tenants[req.PathValue("organization")]
	authorization := req.Header.Values("Authorization")
	var token string
	if len(authorization) == 1 {
		scheme, value, _ := strings.Cut(authorization[0], " ")
		if strings.EqualFold(scheme, "Bearer") {
			token = value
		}
	}
	digest := sha256.Sum256([]byte(token))
	if !ok || len(token) != 64 || subtle.ConstantTimeCompare(digest[:], t.digest) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeFault(w, fault{401, "", "Invalid provisioning credential"})
		return
	}
	kind, id := req.PathValue("kind"), req.PathValue("id")
	base := h.config.origin + prefix + t.Organization
	lookup := []any{t.Organization, kind, t.issuer, t.client}
	ctx := req.Context()
	if kind == "ServiceProviderConfig" && req.Method == http.MethodGet && id == "" {
		writeJSON(w, 200, map[string]any{
			"schemas": []string{core + "ServiceProviderConfig"}, "patch": map[string]bool{"supported": true},
			"etag": map[string]bool{"supported": true}, "filter": map[string]any{"supported": true, "maxResults": 100},
			"bulk": map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
			"sort": map[string]bool{"supported": false}, "changePassword": map[string]bool{"supported": false},
			"authenticationSchemes": []map[string]any{{"type": "oauthbearertoken", "name": "Bearer token", "description": "Tenant provisioning credential", "primary": true}},
		})
		return
	}
	if (kind != "Users" && kind != "Groups") || (id != "" && !wire.ValidUUID(id)) {
		writeFault(w, missing)
		return
	}
	var result resource
	var code int
	var err error
	switch {
	case req.Method == http.MethodGet && id == "":
		err = h.list(w, req, kind, base, lookup)
		if err != nil {
			writeFault(w, err)
		}
		return
	case req.Method == http.MethodGet:
		result, err = readResource(h.db.QueryRowContext(ctx, "SELECT "+columns+" FROM scim_resources WHERE "+scope+" AND id=? AND deleted=0", append(lookup, id)...))
		code = 200
	default:
		err = h.mutate(w, req, t, kind, id, lookup, &result, &code)
	}
	if err != nil {
		writeFault(w, err)
		return
	}
	if code == 204 {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("ETag", result.tag())
	if req.Method == http.MethodPost {
		w.Header().Set("Location", base+"/"+kind+"/"+result.id)
	}
	writeJSON(w, code, result.output(kind, base))
}

func (h handler) list(w http.ResponseWriter, req *http.Request, kind, base string, args []any) error {
	query := req.URL.Query()
	count, start := 100, 1
	var err error
	if query.Has("count") {
		count, err = strconv.Atoi(query.Get("count"))
		if err != nil || count < 0 {
			return invalidValue
		}
		count = min(count, 100)
	}
	if query.Has("startIndex") {
		start, err = strconv.Atoi(query.Get("startIndex"))
		if err != nil || start < 1 {
			return invalidValue
		}
	}
	where := scope + " AND deleted=0"
	if expression := query.Get("filter"); expression != "" {
		invalidFilter := fault{400, "invalidFilter", "Unsupported filter"}
		if len(expression) > 512 {
			return invalidFilter
		}
		expr, err := filter.ParseFilter([]byte(expression))
		if err != nil {
			return invalidFilter
		}
		name, column := "userName", "name COLLATE NOCASE"
		if kind == "Groups" {
			name, column = "displayName", "name"
		}
		value, ok := equality(expr, name)
		if !ok {
			value, ok = equality(expr, "externalId")
			column = "external_id"
		}
		if !ok {
			return invalidFilter
		}
		where += " AND " + column + "=?"
		args = append(args, value)
	}
	ctx := req.Context()
	var total int
	data := make([]map[string]any, 0, count)
	// One statement gives a single snapshot for both the page and the count, including empty pages.
	rows, err := h.db.QueryContext(ctx, "WITH matches AS (SELECT "+columns+" FROM scim_resources WHERE "+where+
		"), page AS (SELECT * FROM matches ORDER BY id LIMIT ? OFFSET ?) SELECT "+columns+
		",total FROM (SELECT count(*) AS total FROM matches) LEFT JOIN page ON 1 ORDER BY id", append(args, count, start-1)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r resource
		var id, external, name, members sql.NullString
		var active, deleted sql.NullBool
		var revision sql.NullInt64
		if err := rows.Scan(&id, &external, &name, &active, &members, &deleted, &revision, &r.account, &total); err != nil {
			return err
		}
		if id.Valid {
			r.id, r.external, r.name, r.active, r.revision = id.String, external.String, name.String, active.Bool, int(revision.Int64)
			if err := json.Unmarshal([]byte(members.String), &r.members); err != nil {
				return err
			}
			data = append(data, r.output(kind, base))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"schemas": []string{messages + "ListResponse"}, "totalResults": total, "itemsPerPage": len(data), "startIndex": start, "Resources": data})
	return nil
}

func (h handler) mutate(w http.ResponseWriter, req *http.Request, t tenant, kind, id string, args []any, result *resource, code *int) error {
	req.Body = http.MaxBytesReader(w, req.Body, 256<<10)
	d := json.NewDecoder(req.Body)
	var attrs attributes
	var delta patch
	switch req.Method {
	case http.MethodPost, http.MethodPut:
		if d.Decode(&attrs) != nil || d.Decode(new(any)) != io.EOF || !slices.Equal(attrs.Schemas, []string{schema(kind)}) {
			return invalidValue
		}
	case http.MethodPatch:
		if d.Decode(&delta) != nil || d.Decode(new(any)) != io.EOF {
			return invalidValue
		}
	}
	ctx := req.Context()
	err := store.Transaction(ctx, h.db, func(tx *sql.Tx) error {
		r := resource{active: true, revision: 1}
		existing := req.Method != http.MethodPost
		if existing {
			var err error
			r, err = readResource(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM scim_resources WHERE "+scope+" AND id=?", append(args, id)...))
			if err != nil {
				return err
			}
			if r.deleted {
				if req.Method == http.MethodDelete {
					*code = 204
					return nil
				}
				return missing
			}
			if req.Header.Get("If-Match") != r.tag() {
				return stale
			}
		}
		next := r
		next.members = slices.Clone(r.members)
		switch req.Method {
		case http.MethodDelete:
			next.active, next.deleted = false, true
		case http.MethodPatch:
			if err := next.patch(kind, delta); err != nil {
				return err
			}
		default:
			if err := next.apply(kind, attrs, true); err != nil {
				return err
			}
		}
		if !validText(next.name) || !validText(next.external) || len(next.members) > 1000 {
			return invalidValue
		}
		slices.Sort(next.members)
		next.members = slices.Compact(next.members)
		*code = 200
		if existing && r.name == next.name && r.active == next.active && r.deleted == next.deleted && slices.Equal(r.members, next.members) {
			*result = r
			return nil
		}
		if !existing {
			previous, err := readResource(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM scim_resources WHERE "+scope+" AND external_id=?", append(args, next.external)...))
			if err == nil {
				if previous.deleted || previous.name != next.name || previous.active != next.active || !slices.Equal(previous.members, next.members) {
					return conflict
				}
				*result = previous
				return nil
			}
			if !errors.Is(err, missing) {
				return err
			}
			next.id, err = auth.NewUUID()
			if err != nil {
				return err
			}
			if kind == "Users" {
				if err := findLinkedAccount(ctx, tx, t, &next); err != nil {
					return err
				}
			}
			*code = 201
		} else {
			next.revision++
		}
		if kind == "Groups" && !next.deleted {
			if err := checkMembers(ctx, tx, t, next.members); err != nil {
				return err
			}
		}
		memberJSON, err := json.Marshal(next.members)
		if err != nil {
			return err
		}
		if existing {
			_, err = tx.ExecContext(ctx, `UPDATE scim_resources SET name=?,active=?,deleted=?,members=?,revision=?
				WHERE organization_id=? AND kind=? AND id=?`, next.name, next.active, next.deleted, string(memberJSON), next.revision, t.Organization, kind, next.id)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO scim_resources(organization_id,kind,id,external_id,name,active,members,issuer,client_id,account_id)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, t.Organization, kind, next.id, next.external, next.name, next.active, string(memberJSON), t.issuer, t.client, next.account)
		}
		if err != nil {
			return err
		}
		if kind == "Users" && !next.active && next.account.Valid {
			if err := h.revoke(ctx, tx, t.Organization, next.account.String); err != nil {
				return err
			}
		}
		if kind == "Users" && next.deleted {
			_, err := tx.ExecContext(ctx, `UPDATE scim_resources SET revision=revision+1,
				members=(SELECT json_group_array(value) FROM json_each(members) WHERE value<>?1)
				WHERE organization_id=?2 AND kind='Groups' AND deleted=0
				AND EXISTS(SELECT 1 FROM json_each(members) WHERE value=?1)`, next.id, t.Organization)
			if err != nil {
				return err
			}
		}
		if next.deleted {
			*code = 204
		}
		*result = next
		return h.audit.Write(ctx, tx, audit.Entry{ActorKind: "scim", Action: "organization.scim." + strings.ToLower(kind) + "." + strings.ToLower(req.Method),
			Target: next.id, OrganizationID: t.Organization, OrganizationResource: next.id, Outcome: "ok"})
	})
	var sqlErr *sqlite.Error
	if errors.As(err, &sqlErr) && sqlErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return conflict
	}
	return err
}

func findLinkedAccount(ctx context.Context, tx *sql.Tx, t tenant, next *resource) error {
	var safe bool
	err := tx.QueryRowContext(ctx, `SELECT l.account_id, m.role='member' AND o.owner_id<>l.account_id AND a.role='user'
		FROM oidc_links l JOIN organizations o ON o.id=l.organization_id
		JOIN organization_members m USING(organization_id,account_id)
		JOIN accounts a ON a.id=l.account_id
		WHERE l.organization_id=? AND l.issuer=? AND l.client_id=? AND l.subject=?`,
		t.Organization, t.issuer, t.client, next.external).Scan(&next.account, &safe)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && !safe {
		return fault{409, "", "Local administrator cannot be managed by SCIM"}
	}
	return err
}

func checkMembers(ctx context.Context, tx *sql.Tx, t tenant, members []string) error {
	for _, id := range members {
		if !wire.ValidUUID(id) {
			return invalidValue
		}
	}
	if len(members) == 0 {
		return nil
	}
	encoded, err := json.Marshal(members)
	if err != nil {
		return err
	}
	var count int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM scim_resources
		WHERE organization_id=? AND kind='Users' AND issuer=? AND client_id=? AND deleted=0
		AND id IN (SELECT value FROM json_each(?))`, t.Organization, t.issuer, t.client, string(encoded)).Scan(&count)
	if err == nil && count != len(members) {
		return invalidValue
	}
	return err
}

func (h handler) revoke(ctx context.Context, tx *sql.Tx, org, account string) error {
	// Organization membership removal invalidates the organization revision and cascades to
	// OIDC links, their sessions, and machines held by this member.
	if _, err := tx.ExecContext(ctx, "DELETE FROM organization_members WHERE organization_id=? AND account_id=?", org, account); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE organization_grants SET revoked_at=?
		WHERE organization_id=? AND subject_account=? AND revoked_at IS NULL`, h.audit.Clock.Now().Unix(), org, account)
	return err
}

func writeFault(w http.ResponseWriter, err error) {
	f := fault{500, "", "Provisioning service unavailable"}
	errors.As(err, &f)
	data := map[string]any{"schemas": []string{messages + "Error"}, "status": strconv.Itoa(f.code), "detail": f.text}
	if f.kind != "" {
		data["scimType"] = f.kind
	}
	writeJSON(w, f.code, data)
}

func writeJSON(w http.ResponseWriter, code int, data any) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(data)
}
