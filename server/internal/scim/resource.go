package scim

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	filter "github.com/scim2/filter-parser/v2"
	"quietdesk/account/wire"
)

const core = "urn:ietf:params:scim:schemas:core:2.0:"
const messages = "urn:ietf:params:scim:api:messages:2.0:"

type fault struct {
	code int
	kind string
	text string
}

func (f fault) Error() string { return f.text }

var invalidValue = fault{400, "invalidValue", "Invalid resource attributes"}
var missing = fault{404, "", "Resource unavailable"}
var conflict = fault{409, "uniqueness", "Resource identifier is already in use"}
var stale = fault{412, "", "Fetch the current resource version before retrying"}

type resource struct {
	id, external, name string
	active, deleted    bool
	members            []string
	revision           int
	account            sql.NullString
}

func (r resource) tag() string { return fmt.Sprintf("\"%d\"", r.revision) }

type scanner interface{ Scan(...any) error }

func readResource(row scanner) (resource, error) {
	var r resource
	var members string
	err := row.Scan(&r.id, &r.external, &r.name, &r.active, &members, &r.deleted, &r.revision, &r.account)
	if errors.Is(err, sql.ErrNoRows) {
		return r, missing
	}
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal([]byte(members), &r.members)
}

func schema(kind string) string {
	return core + strings.TrimSuffix(kind, "s")
}

type member struct {
	Value string `json:"value"`
}

type attributes struct {
	Schemas     []string  `json:"schemas"`
	External    *string   `json:"externalId"`
	UserName    *string   `json:"userName"`
	DisplayName *string   `json:"displayName"`
	Active      *bool     `json:"active"`
	Members     *[]member `json:"members"`
}

func (r *resource) apply(kind string, a attributes, replace bool) error {
	if a.External != nil {
		if r.external != "" && r.external != *a.External {
			return fault{400, "mutability", "externalId is immutable"}
		}
		r.external = *a.External
	}
	if kind == "Users" {
		if a.Members != nil {
			return invalidValue
		}
		if a.UserName != nil {
			r.name = *a.UserName
		} else if replace {
			return invalidValue
		}
		if a.Active != nil {
			r.active = *a.Active
		}
		return nil
	}
	if a.UserName != nil || a.Active != nil {
		return invalidValue
	}
	if a.DisplayName != nil {
		r.name = *a.DisplayName
	} else if replace {
		return invalidValue
	}
	if replace || a.Members != nil {
		r.members = nil
		if a.Members != nil {
			for _, m := range *a.Members {
				r.members = append(r.members, m.Value)
			}
		}
	}
	return nil
}

type patch struct {
	Schemas []string `json:"schemas"`
	Ops     []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		Value json.RawMessage `json:"value"`
	} `json:"Operations"`
}

func (r *resource) patch(kind string, p patch) error {
	if !slices.Equal(p.Schemas, []string{messages + "PatchOp"}) || len(p.Ops) == 0 || len(p.Ops) > 100 {
		return invalidValue
	}
	for _, op := range p.Ops {
		action := strings.ToLower(op.Op)
		switch {
		case (action == "add" || action == "replace") && op.Path == "":
			var a attributes
			if json.Unmarshal(op.Value, &a) != nil {
				return invalidValue
			}
			if err := r.apply(kind, a, false); err != nil {
				return err
			}
		case kind == "Groups" && strings.EqualFold(op.Path, "members"):
			var values []member
			if action != "remove" && (json.Unmarshal(op.Value, &values) != nil || values == nil) {
				return invalidValue
			}
			switch action {
			case "remove", "replace":
				r.members = nil
			case "add":
			default:
				return invalidValue
			}
			for _, m := range values {
				r.members = append(r.members, m.Value)
			}
		case kind == "Groups" && action == "remove" && len(op.Path) <= 256:
			path, err := filter.ParsePath([]byte(op.Path))
			if err != nil || path.AttributePath.URIPrefix != nil || path.AttributePath.SubAttribute != nil || path.SubAttribute != nil || !strings.EqualFold(path.AttributePath.AttributeName, "members") {
				return invalidValue
			}
			value, ok := equality(path.ValueExpression, "value")
			if !ok || !wire.ValidUUID(value) {
				return invalidValue
			}
			r.members = slices.DeleteFunc(r.members, func(id string) bool { return id == value })
		case (action == "add" || action == "replace") &&
			((kind == "Users" && (strings.EqualFold(op.Path, "userName") || strings.EqualFold(op.Path, "active"))) ||
				(kind == "Groups" && strings.EqualFold(op.Path, "displayName"))):
			if strings.EqualFold(op.Path, "active") {
				var active *bool
				if json.Unmarshal(op.Value, &active) != nil || active == nil {
					return invalidValue
				}
				r.active = *active
			} else if json.Unmarshal(op.Value, &r.name) != nil {
				return invalidValue
			}
		default:
			return fault{400, "invalidPath", "Unsupported patch path"}
		}
	}
	return nil
}

func equality(expr filter.Expression, attribute string) (string, bool) {
	e, ok := expr.(*filter.AttributeExpression)
	if !ok || e.Operator != filter.EQ || e.AttributePath.URIPrefix != nil ||
		e.AttributePath.SubAttribute != nil || !strings.EqualFold(e.AttributePath.AttributeName, attribute) {
		return "", false
	}
	value, ok := e.CompareValue.(string)
	return value, ok
}

func validText(s string) bool {
	return len(s) > 0 && len(s) <= 255 && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, unicode.IsControl)
}

func (r resource) output(kind, base string) map[string]any {
	out := map[string]any{"schemas": []string{schema(kind)}, "id": r.id, "externalId": r.external,
		"meta": map[string]string{"resourceType": strings.TrimSuffix(kind, "s"), "location": base + "/" + kind + "/" + r.id, "version": r.tag()}}
	if kind == "Users" {
		out["userName"], out["active"] = r.name, r.active
	} else {
		members := make([]member, 0, len(r.members))
		for _, id := range r.members {
			members = append(members, member{id})
		}
		out["displayName"], out["members"] = r.name, members
	}
	return out
}
