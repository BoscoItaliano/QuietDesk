package organizations

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

const organizationArchiveLimit = 100

type ArchiveRow struct {
	Source, At, Expires    int64
	State, Ticket, Session string
	Participant, Approved  bool
}

type ArchivePage struct {
	Manage bool
	Rows   []ArchiveRow
}

type ArchiveExcerpt struct {
	Source, At               int64
	Action, Outcome, Session string
}

// The authenticated host's original claim and the signed controller grant identify the two voters.
const archiveCandidates = `SELECT a.id,a.at,a.action,a.outcome,g.id AS session,g.subject_account,a.account_id,g.expires_at
	FROM organization_grants g
	JOIN audit a ON a.correlation_id=g.id AND a.organization_id=g.organization_id
		AND a.actor_id=g.audience AND a.action='organization.grant.claimed'
	JOIN organizations o ON o.id=g.organization_id AND o.revision=g.revision
	JOIN organization_machines om ON om.machine_id=g.machine_id AND om.organization_id=g.organization_id
		AND om.custodian_id=a.account_id
	JOIN managed_machines mm ON mm.id=om.machine_id AND mm.version=g.machine_version
		AND mm.state='bound' AND mm.device_uuid=g.audience
	JOIN organization_members cm ON cm.organization_id=o.id AND cm.account_id=g.subject_account
	JOIN organization_members hm ON hm.organization_id=o.id AND hm.account_id=a.account_id
	JOIN devices cd ON cd.uuid=g.subject_device AND cd.account_id=cm.account_id AND cd.status='active'
	JOIN devices hd ON hd.uuid=g.audience AND hd.account_id=hm.account_id AND hd.status='active'
	JOIN accounts ca ON ca.id=cm.account_id AND ca.status='active'
	JOIN accounts ha ON ha.id=hm.account_id AND ha.status='active'
	WHERE o.id=?1 AND g.expires_at>?2 AND g.claimed_at IS NOT NULL AND g.revoked_at IS NULL
		AND g.subject_account<>a.account_id AND ?3 IN (g.subject_account,a.account_id)
		AND NOT EXISTS(SELECT 1 FROM audit e WHERE e.correlation_id=g.id
			AND e.organization_id=o.id AND e.action='organization.session.ended')
		AND g.access_request_id IS NULL
		AND g.claimed_at>COALESCE((SELECT CAST(value AS INTEGER) FROM meta WHERE key='organization_archive_restored_at'),0)`

func (s *Service) ListArchive(ctx context.Context, org, account string) (page ArchivePage, err error) {
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		principal, err := Principal(ctx, tx, org, account)
		if err != nil {
			return err
		}
		page.Manage = principal.Role.Manages()
		now := s.Clock.Now().Unix()
		rows, err := tx.QueryContext(ctx, `WITH available AS (`+archiveCandidates+`)
			SELECT v.id, v.at, COALESCE(r.expires_at,v.expires_at), COALESCE(r.state,'pending'), '', v.session, 1,
				COALESCE(CASE WHEN r.controller=?3 THEN r.controller_approved ELSE r.host_approved END,0)
			FROM available v LEFT JOIN organization_event_archive r ON r.organization_id=?1 AND r.source_id=v.id
			WHERE r.state IS NULL OR r.state='pending'
			UNION ALL
			SELECT source_id,0,expires_at,state,COALESCE(ticket,''),'',?3 IN (controller,host),1
			FROM organization_event_archive WHERE organization_id=?1 AND expires_at>?2 AND state='archived'
				AND (?4 OR ?3 IN (controller,host))
			ORDER BY 1 DESC`, org, now, account, page.Manage)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row ArchiveRow
			if err := rows.Scan(&row.Source, &row.At, &row.Expires, &row.State, &row.Ticket, &row.Session, &row.Participant, &row.Approved); err != nil {
				return err
			}
			page.Rows = append(page.Rows, row)
		}
		return rows.Err()
	})
	return page, err
}

func (s *Service) ChangeArchive(ctx context.Context, org, account string, source int64, action, ticket string) error {
	if source <= 0 {
		return invalid()
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		principal, err := Principal(ctx, tx, org, account)
		if err != nil {
			return err
		}
		now := s.Clock.Now().Unix()
		var result sql.Result
		switch action {
		case "approve":
			return s.approveArchive(ctx, tx, org, account, source, now)
		case "revoke":
			// Record a refusal even if neither side has voted yet.
			if _, err := tx.ExecContext(ctx, `INSERT INTO organization_event_archive
				(organization_id,source_id,controller,host,expires_at)
				SELECT ?1,v.id,v.subject_account,v.account_id,v.expires_at
				FROM (`+archiveCandidates+`) v WHERE v.id=?4 ON CONFLICT DO NOTHING`, org, now, account, source); err != nil {
				return err
			}
			result, err = closeArchive(ctx, tx, org, source, now, account)
		case "delete":
			if !principal.Role.Manages() {
				return denied()
			}
			result, err = closeArchive(ctx, tx, org, source, now, "")
		case "confirm", "unlink":
			if !principal.Role.Manages() {
				return denied()
			}
			if action == "unlink" {
				ticket = ""
			} else if !wire.ValidUUID(ticket) {
				return invalid()
			}
			result, err = linkArchive(ctx, tx, org, account, source, now, ticket)
		default:
			return invalid()
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return found(sql.ErrNoRows)
		}
		return s.archiveAudit(ctx, tx, org, account, source, action)
	})
}

func linkArchive(ctx context.Context, tx *sql.Tx, org, account string, source, now int64, ticket string) (sql.Result, error) {
	return tx.ExecContext(ctx, `UPDATE organization_event_archive SET ticket=NULLIF(?4,'')
		WHERE organization_id=?1 AND source_id=?2 AND expires_at>?3 AND state='archived'
		AND (?4='' OR (
			EXISTS(SELECT 1 FROM audit r WHERE r.organization_id=?1 AND r.correlation_id='audit:'||?2
				AND r.account_id=?5 AND r.action='organization.archive.read')
			AND EXISTS(SELECT 1 FROM helpdesk_tickets t WHERE t.id=?4 AND t.organization_id=?1
				AND t.requester=host AND t.technician=controller AND t.state='open')))`, org, source, now, ticket, account)
}

func closeArchive(ctx context.Context, tx *sql.Tx, org string, source, now int64, participant string) (sql.Result, error) {
	return tx.ExecContext(ctx, `UPDATE organization_event_archive SET state='closed',sealed_key=NULL,payload=NULL,ticket=NULL
		WHERE organization_id=? AND source_id=? AND expires_at>? AND state<>'closed'
			AND ((?4='' AND state='archived') OR ?4 IN (controller,host))`, org, source, now, participant)
}

func (s *Service) approveArchive(ctx context.Context, tx *sql.Tx, org, account string, source, now int64) error {
	var excerpt ArchiveExcerpt
	var controller, host string
	var grantExpiry int64
	err := tx.QueryRowContext(ctx, archiveCandidates+` AND a.id=?4`, org, now, account, source).
		Scan(&excerpt.Source, &excerpt.At, &excerpt.Action, &excerpt.Outcome, &excerpt.Session, &controller, &host, &grantExpiry)
	if err != nil {
		return found(err)
	}

	var state string
	var controllerApproved, hostApproved bool
	err = tx.QueryRowContext(ctx, `SELECT state,controller_approved,host_approved FROM organization_event_archive
		WHERE organization_id=? AND source_id=?`, org, source).Scan(&state, &controllerApproved, &hostApproved)
	if errors.Is(err, sql.ErrNoRows) {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM organization_event_archive
			WHERE organization_id=? AND expires_at>? AND state<>'closed'`, org, now).Scan(&n); err != nil {
			return err
		}
		if n >= organizationArchiveLimit {
			return conflict("组织事件归档已达容量上限")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO organization_event_archive
			(organization_id,source_id,controller,host,expires_at) VALUES(?,?,?,?,?)`, org, source, controller, host, grantExpiry); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if state == "closed" {
		return denied()
	}
	if state == "archived" || (controller == account && controllerApproved) || (host == account && hostApproved) {
		return nil
	}

	controllerApproved = controllerApproved || controller == account
	hostApproved = hostApproved || host == account
	if controllerApproved && hostApproved {
		if err := s.sealArchive(ctx, tx, org, excerpt); err != nil {
			return err
		}
		return s.archiveAudit(ctx, tx, org, account, source, "archive")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE organization_event_archive SET controller_approved=?,host_approved=?
		WHERE organization_id=? AND source_id=?`, controllerApproved, hostApproved, org, source); err != nil {
		return err
	}
	return s.archiveAudit(ctx, tx, org, account, source, "approve")
}

func (s *Service) sealArchive(ctx context.Context, tx *sql.Tx, org string, excerpt ArchiveExcerpt) error {
	settings, err := config.Read(ctx, tx)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(excerpt)
	if err != nil {
		return err
	}
	var key [32]byte
	defer clear(key[:])
	rand.Read(key[:])
	contentCipher, err := secret.New(key)
	if err != nil {
		return err
	}
	aad := secret.OrganizationArchiveAAD(strconv.FormatInt(excerpt.Source, 10), org)
	_, err = tx.ExecContext(ctx, `UPDATE organization_event_archive SET state='archived',controller_approved=1,host_approved=1,expires_at=?,sealed_key=?,payload=?
		WHERE organization_id=? AND source_id=?`, excerpt.At+int64(min(30, settings.AuditDays))*86400,
		s.Cipher.Seal(key[:], aad), contentCipher.Seal(payload, aad), org, excerpt.Source)
	return err
}

func (s *Service) ReadArchive(ctx context.Context, org, account string, source int64) (excerpt ArchiveExcerpt, err error) {
	err = store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, org, account); err != nil {
			return err
		}
		var key, payload []byte
		err := tx.QueryRowContext(ctx, `SELECT sealed_key,payload FROM organization_event_archive
			WHERE organization_id=? AND source_id=? AND state='archived' AND expires_at>?`,
			org, source, s.Clock.Now().Unix()).Scan(&key, &payload)
		if err != nil {
			return found(err)
		}
		aad := secret.OrganizationArchiveAAD(strconv.FormatInt(source, 10), org)
		key, err = s.Cipher.Open(key, aad)
		if err != nil {
			return err
		}
		defer clear(key)
		if len(key) != 32 {
			return errors.New("invalid event archive key length")
		}
		contentCipher, err := secret.New([32]byte(key))
		if err != nil {
			return err
		}
		payload, err = contentCipher.Open(payload, aad)
		if err != nil {
			return err
		}
		defer clear(payload)
		if err := json.Unmarshal(payload, &excerpt); err != nil {
			return err
		}
		return s.archiveAudit(ctx, tx, org, account, source, "read")
	})
	if err != nil {
		return ArchiveExcerpt{}, err
	}
	return excerpt, nil
}

func (s *Service) archiveAudit(ctx context.Context, tx *sql.Tx, org, account string, source int64, action string) error {
	id := strconv.FormatInt(source, 10)
	return s.Audit.Write(ctx, tx, audit.Entry{ActorKind: "account", ActorID: account, AccountID: account,
		Action: "organization.archive." + action, Target: id, OrganizationID: org, OrganizationResource: id,
		CorrelationID: "audit:" + id, Outcome: "ok"})
}

func RewrapArchive(ctx context.Context, tx *sql.Tx, current, next *secret.Cipher) error {
	return secret.RewrapColumn(ctx, tx, current, next, "organization_event_archive", "sealed_key", "source_id", "organization_id",
		secret.OrganizationArchiveAAD)
}
