package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/outbound"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

const (
	WebhookHelpdeskScope = "helpdesk:signal"
	webhookAttempts      = 8
	webhookTimeout       = 20 * time.Second
	webhookLeaseSeconds  = 60
)

type WebhookWorker struct {
	db     *sql.DB
	clock  clock.Clock
	cipher *secret.Cipher
	client *http.Client
}

func NewWebhookWorker(db *sql.DB, c clock.Clock, cipher *secret.Cipher) *WebhookWorker {
	return &WebhookWorker{db: db, clock: c, cipher: cipher, client: outbound.NewClient(nil)}
}

type webhookEvent struct {
	Version      int    `json:"version"`
	ID           string `json:"id"`
	AuditID      int64  `json:"auditId"`
	Organization string `json:"organizationId"`
	Scope        string `json:"scope"`
	Action       string `json:"action"`
	Outcome      string `json:"outcome"`
	At           int64  `json:"at"`
}

type webhookJob struct {
	event                             webhookEvent
	destination, endpoint, kid, lease string
	key                               []byte
	attempts                          int
}

func (w *WebhookWorker) claim(ctx context.Context) (webhookJob, error) {
	var job webhookJob
	now := w.clock.Now().Unix()
	err := store.Transaction(ctx, w.db, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT j.destination,j.audit_id,j.attempts,d.endpoint,d.key_id,d.signing_key,
			d.organization_id,d.scope,a.action,COALESCE(a.outcome,''),a.at
			FROM organization_webhook_deliveries j JOIN organization_webhooks d ON d.id=j.destination
			JOIN audit a ON a.id=j.audit_id AND a.organization_id=d.organization_id
			WHERE j.state='pending' AND j.due_at<=? AND j.lease_until<=? AND d.revoked_at IS NULL
			ORDER BY j.due_at,j.audit_id,j.destination LIMIT 1`, now, now).
			Scan(&job.destination, &job.event.AuditID, &job.attempts, &job.endpoint, &job.kid, &job.key,
				&job.event.Organization, &job.event.Scope, &job.event.Action, &job.event.Outcome, &job.event.At)
		if err != nil {
			return err
		}
		job.lease, err = auth.NewUUID()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE organization_webhook_deliveries SET lease=?,lease_until=?
			WHERE destination=? AND audit_id=?`, job.lease, now+webhookLeaseSeconds, job.destination, job.event.AuditID)
		return err
	})
	job.event.Version = 1
	job.event.ID = job.destination + ":" + strconv.FormatInt(job.event.AuditID, 10)
	return job, err
}

// Deliver claims at most one job. The lease permits another process to recover
// an interrupted delivery. A late completion can only update its own claim.
func (w *WebhookWorker) Deliver(ctx context.Context) (bool, error) {
	job, err := w.claim(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	status, retryAfter := w.post(ctx, job)
	now := w.clock.Now().Unix()
	attempts := job.attempts + 1
	state, due := "pending", now+max(15<<job.attempts, retryAfter)
	switch {
	case status >= 200 && status < 300:
		state = "delivered"
	case attempts >= webhookAttempts:
		state = "dead"
	}
	_, err = w.db.ExecContext(ctx, `UPDATE organization_webhook_deliveries
		SET state=?,attempts=?,due_at=?,http_status=?,lease=NULL,lease_until=0
		WHERE destination=? AND audit_id=? AND lease=?`, state, attempts, due, status, job.destination, job.event.AuditID, job.lease)
	return true, err
}

func (w *WebhookWorker) post(ctx context.Context, job webhookJob) (int, int64) {
	key, err := w.cipher.Open(job.key, secret.OrganizationWebhookAAD(job.destination, job.event.Organization))
	if err != nil {
		return 0, 0
	}
	defer clear(key)
	body, err := json.Marshal(job.event)
	if err != nil {
		return 0, 0
	}
	ctx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, job.endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, 0
	}
	stamp := strconv.FormatInt(w.clock.Now().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("v1\n" + job.kid + "\n" + stamp + "\n"))
	mac.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", job.event.ID)
	req.Header.Set("X-QuietDesk-Key-ID", job.kid)
	req.Header.Set("X-QuietDesk-Timestamp", stamp)
	req.Header.Set("X-QuietDesk-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := w.client.Do(req)
	if err != nil {
		return 0, 0
	}
	defer resp.Body.Close()
	var retryAfter int64
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retryAfter = retryDelay(resp.Header.Get("Retry-After"), w.clock.Now())
	}
	return resp.StatusCode, retryAfter
}

func retryDelay(header string, now time.Time) int64 {
	seconds, err := strconv.ParseInt(header, 10, 64)
	if err != nil {
		if date, err := http.ParseTime(header); err == nil {
			seconds = date.Unix() - now.Unix()
		}
	}
	return min(max(0, seconds), 86400)
}
