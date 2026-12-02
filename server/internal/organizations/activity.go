package organizations

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

const (
	AuditRead        = "audit:read"
	AuditExport      = "audit:export"
	AuditExportLimit = 1000
)

type AuditRecord struct {
	ID            int64  `json:"id"`
	At            int64  `json:"at"`
	ActorKind     string `json:"actorKind"`
	Actor         string `json:"actor"`
	Target        string `json:"target"`
	Action        string `json:"action"`
	Outcome       string `json:"outcome"`
	CorrelationID string `json:"correlationId,omitempty"`
}

type AuditFilter struct {
	From, Until, Before int64
	Limit               int
}

type AuditPage struct {
	Records []AuditRecord `json:"records"`
	Next    int64         `json:"next,omitempty"`
}

func (s *Service) ParseAuditFilter(q url.Values) (AuditFilter, error) {
	now := s.Clock.Now().Unix()
	f := AuditFilter{From: now - 30*86400, Until: now + 1, Limit: 50}
	for _, field := range []struct {
		name  string
		value *int64
	}{
		{"from", &f.From}, {"until", &f.Until}, {"before", &f.Before},
	} {
		if raw := q.Get(field.name); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v <= 0 {
				return f, invalid()
			}
			*field.value = v
		}
	}
	if raw := q.Get("limit"); raw != "" {
		var err error
		f.Limit, err = strconv.Atoi(raw)
		if err != nil || f.Limit < 1 || f.Limit > 100 {
			return f, invalid()
		}
	}
	if f.From < 0 || f.Until <= f.From || f.Until-f.From > 366*86400 {
		return f, invalid()
	}
	return f, nil
}

type AuditPrincipal func(context.Context, store.DBTX) (string, error)

func WebAuditPrincipal(account string) AuditPrincipal {
	return func(context.Context, store.DBTX) (string, error) { return account, nil }
}

func (s *Service) TokenAuditPrincipal(org, header, scope string) AuditPrincipal {
	return func(ctx context.Context, db store.DBTX) (string, error) {
		raw, ok := strings.CutPrefix(header, "Bearer ")
		digest, err := auth.TokenDigest(raw)
		if !ok || err != nil {
			return "", denied()
		}
		var account string
		err = db.QueryRowContext(ctx, `SELECT account_id FROM organization_management_tokens
			WHERE organization_id=? AND token_hash=? AND scope=? AND revoked_at IS NULL AND expires_at>?`,
			org, digest, scope, s.Clock.Now().Unix()).Scan(&account)
		if errors.Is(err, sql.ErrNoRows) {
			return "", denied()
		}
		return account, err
	}
}

func requireManager(ctx context.Context, db store.DBTX, org, account string) error {
	principal, err := Principal(ctx, db, org, account)
	if err == nil && !principal.Role.Manages() {
		return denied()
	}
	return err
}

// AuditPage pairs the role check and tenant-filtered read in the same database snapshot.
func (s *Service) ReadAudit(ctx context.Context, principal AuditPrincipal, org string, f AuditFilter) (AuditPage, error) {
	page := AuditPage{Records: []AuditRecord{}}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	account, err := principal(ctx, tx)
	if err != nil {
		return page, err
	}
	if err := requireManager(ctx, tx, org, account); err != nil {
		return page, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,at,actor_kind,actor_id,organization_resource,action,outcome,COALESCE(correlation_id,'')
		FROM audit WHERE organization_id=? AND at>=? AND at<? AND id<?
		ORDER BY id DESC LIMIT ?`, org, f.From, f.Until, cursorUpper(f.Before), f.Limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Records) == f.Limit {
			page.Next = page.Records[f.Limit-1].ID
			break
		}
		var record AuditRecord
		if err := rows.Scan(&record.ID, &record.At, &record.ActorKind, &record.Actor, &record.Target, &record.Action, &record.Outcome, &record.CorrelationID); err != nil {
			return page, err
		}
		page.Records = append(page.Records, record)
	}
	return page, rows.Err()
}

func cursorUpper(before int64) int64 {
	if before == 0 {
		return 1<<63 - 1
	}
	return before
}

func (r AuditRecord) CSV() []string {
	fields := []string{strconv.FormatInt(r.ID, 10), time.Unix(r.At, 0).UTC().Format(time.RFC3339),
		r.ActorKind, r.Actor, r.Target, r.Action, r.Outcome, r.CorrelationID}
	for i, field := range fields {
		trimmed := strings.TrimSpace(field)
		if strings.HasPrefix(field, "\t") || strings.HasPrefix(field, "\r") || strings.HasPrefix(field, "\n") ||
			trimmed != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(trimmed)[0]) {
			fields[i] = "'" + field
		}
	}
	return fields
}
