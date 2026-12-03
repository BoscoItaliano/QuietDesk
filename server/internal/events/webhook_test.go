package events

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

// testDesk is a local ticket connector. The ticket and its idempotency key are
// written together, so retries after an ambiguous HTTP response are harmless.
type testDesk struct {
	mu       sync.Mutex
	now      func() time.Time
	db       *sql.DB
	keys     map[string]string
	attempts []webhookEvent
	status   int
	ackOnce  bool
	offline  bool
	siem     []webhookEvent
}

func (d *testDesk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.offline {
		panic(http.ErrAbortHandler)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	kid, stamp := r.Header.Get("X-QuietDesk-Key-ID"), r.Header.Get("X-QuietDesk-Timestamp")
	key, known := d.keys[kid]
	at, parseErr := strconv.ParseInt(stamp, 10, 64)
	expected := hmac.New(sha256.New, []byte(key))
	expected.Write([]byte("v1\n" + kid + "\n" + stamp + "\n"))
	expected.Write(body)
	given, hexErr := hex.DecodeString(strings.TrimPrefix(r.Header.Get("X-QuietDesk-Signature"), "v1="))
	if err != nil || parseErr != nil || hexErr != nil || !known || at < d.now().Unix()-300 || at > d.now().Unix()+300 ||
		!hmac.Equal(given, expected.Sum(nil)) || !strings.HasPrefix(r.Header.Get("X-QuietDesk-Signature"), "v1=") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var e webhookEvent
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&e); err != nil || e.Version != 1 || e.ID == "" || e.ID != r.Header.Get("Idempotency-Key") ||
		e.Organization != "org-a" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if e.Scope == "audit:export" && e.Action == "organization.policy.write" {
		d.siem = append(d.siem, e)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if e.Scope != WebhookHelpdeskScope || e.Action != "helpdesk.create" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	d.attempts = append(d.attempts, e)
	if d.status != 0 {
		w.Header().Set("Retry-After", "90")
		w.WriteHeader(d.status)
		return
	}
	if _, err := d.db.ExecContext(r.Context(), `INSERT INTO test_tickets(event_id,audit_id)
		VALUES(?,?) ON CONFLICT(event_id) DO NOTHING`, e.ID, e.AuditID); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if d.ackOnce {
		d.ackOnce = false
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func webhookExec(t *testing.T, db *sql.DB, statement string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), statement, args...); err != nil {
		t.Fatal(err)
	}
}

func TestWebhookDeliveryWithLocalTicketConnector(t *testing.T) {
	db, err := store.Open(t.Context(), t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	receiverDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test-tickets.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer receiverDB.Close()
	webhookExec(t, receiverDB, "CREATE TABLE test_tickets(event_id TEXT PRIMARY KEY,audit_id INTEGER NOT NULL)")
	webhookExec(t, db, `BEGIN; INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
		VALUES('owner','owner','Owner','synthetic',1,1),('admin','admin','Admin','synthetic',1,1);
		INSERT INTO organizations(id,name,owner_id) VALUES('org-a','Org A','owner'),('org-b','Org B','owner');
		INSERT INTO organization_members VALUES('org-a','owner','member'),('org-b','owner','member'),('org-a','admin','admin'); COMMIT;`)
	now := time.Now().UTC().Truncate(time.Second)
	c := clock.Func(func() time.Time { return now })
	cipher, err := secret.New(sha256.Sum256([]byte("synthetic master key")))
	if err != nil {
		t.Fatal(err)
	}
	desk := &testDesk{now: time.Now, db: receiverDB, keys: map[string]string{"original": "synthetic-first", "rotated": "synthetic-outdated"}, status: 429}
	receiver := httptest.NewTLSServer(desk)
	defer receiver.Close()
	seal := func(id, value string) []byte {
		return cipher.Seal([]byte(value), secret.OrganizationWebhookAAD(id, "org-a"))
	}
	webhookExec(t, db, `INSERT INTO organization_webhooks(id,organization_id,account_id,scope,endpoint,key_id,signing_key)
		VALUES('desk','org-a','admin','helpdesk:signal',?,'original',?),
		('siem','org-a','owner','audit:export',?,'original',?)`, receiver.URL, seal("desk", "synthetic-first"), receiver.URL, seal("siem", "synthetic-first"))
	log := audit.Log{Clock: c}
	write := func(org, action string) int64 {
		t.Helper()
		if err := log.Write(t.Context(), db, audit.Entry{ActorKind: "account", ActorID: "private-actor",
			Target: "private-ticket", OrganizationResource: "private-resource", OrganizationID: org, Action: action, Outcome: "ok",
			CorrelationID: "private-mutation", Detail: map[string]any{"password": "synthetic-secret"}}); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := db.QueryRow("SELECT MAX(id) FROM audit").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := write("org-a", "helpdesk.create")
	second := write("org-a", "helpdesk.create")
	write("org-b", "helpdesk.create")
	write("org-a", "organization.session.ended")
	auditID := write("org-a", "organization.policy.write")

	// Keep the verifier clock under the same mutex as the synthetic response state.
	receiverNow := now
	desk.mu.Lock()
	desk.now = func() time.Time { return receiverNow }
	desk.mu.Unlock()
	advance := func(seconds int) {
		now = now.Add(time.Duration(seconds) * time.Second)
		desk.mu.Lock()
		receiverNow = now
		desk.mu.Unlock()
	}
	worker := NewWebhookWorker(db, c, cipher)
	worker.client = receiver.Client()
	deliver := func(w *WebhookWorker, want bool) {
		t.Helper()
		if worked, err := w.Deliver(t.Context()); err != nil || worked != want {
			t.Fatalf("delivery worked=%t, want %t: %v", worked, want, err)
		}
	}
	state := func(id int64, want string, attempts, status int) {
		t.Helper()
		var actual string
		var a, h int
		if err := db.QueryRow("SELECT state,attempts,http_status FROM organization_webhook_deliveries WHERE destination='desk' AND audit_id=?", id).
			Scan(&actual, &a, &h); err != nil || actual != want || a != attempts || h != status {
			t.Fatalf("audit %d: state=%s attempts=%d status=%d error=%v", id, actual, a, h, err)
		}
	}
	deliver(worker, true)
	state(first, "pending", 1, 429)
	desk.mu.Lock()
	desk.status, desk.ackOnce = 0, true
	desk.mu.Unlock()
	deliver(worker, true) // The second ticket commits even though the first is delayed.
	state(second, "pending", 1, 500)
	deliver(worker, true)
	desk.mu.Lock()
	siem := append([]webhookEvent(nil), desk.siem...)
	desk.mu.Unlock()
	if len(siem) != 1 || siem[0].AuditID != auditID {
		t.Fatalf("SIEM received events that did not reconcile to the tenant audit row: %+v", siem)
	}
	var action, outcome string
	var at int64
	if err := db.QueryRow(`SELECT action,outcome,at FROM audit WHERE id=? AND organization_id=?`,
		siem[0].AuditID, siem[0].Organization).Scan(&action, &outcome, &at); err != nil ||
		action != siem[0].Action || outcome != siem[0].Outcome || at != siem[0].At {
		t.Fatalf("SIEM audit mismatch: %v", err)
	}
	deliver(worker, false)
	advance(15)
	deliver(worker, true)
	state(second, "delivered", 2, 204)
	advance(74)
	deliver(worker, false)
	advance(1)

	// Simulate a stopped process after a lease is persisted, then start a new worker.
	claim, err := worker.claim(t.Context())
	if err != nil || claim.event.AuditID != first {
		t.Fatalf("expected first event lease: %v", err)
	}
	restarted := NewWebhookWorker(db, c, cipher)
	restarted.client = receiver.Client()
	deliver(restarted, false)
	advance(webhookLeaseSeconds)
	webhookExec(t, db, "UPDATE organization_webhooks SET key_id=?,signing_key=? WHERE id='desk'", "rotated", seal("desk", "synthetic-new"))
	deliver(restarted, true)
	state(first, "pending", 2, 401)
	desk.mu.Lock()
	desk.keys["rotated"] = "synthetic-new"
	desk.mu.Unlock()
	advance(30)
	deliver(restarted, true)
	state(first, "delivered", 3, 204)

	third := write("org-a", "helpdesk.create")
	desk.mu.Lock()
	desk.offline = true
	desk.mu.Unlock()
	for attempt := 0; attempt < webhookAttempts; attempt++ {
		deliver(restarted, true)
		advance(15 << attempt)
	}
	state(third, "dead", webhookAttempts, 0)
	desk.mu.Lock()
	desk.offline = false
	desk.mu.Unlock()
	webhookExec(t, db, "UPDATE organization_webhook_deliveries SET state='pending',attempts=0,due_at=? WHERE audit_id=?", now.Unix(), third)
	deliver(restarted, true)
	state(third, "delivered", 1, 204)
	var tickets int
	if err := receiverDB.QueryRow("SELECT COUNT(*) FROM test_tickets").Scan(&tickets); err != nil || tickets != 3 {
		t.Fatalf("duplicates or foreign events created tickets: %d, %v", tickets, err)
	}
	desk.mu.Lock()
	var order []string
	for _, e := range desk.attempts {
		order = append(order, strconv.FormatInt(e.AuditID, 10))
	}
	desk.mu.Unlock()
	wantOrder := fmt.Sprintf("%d,%d,%d,%d,%d", first, second, second, first, third)
	if strings.Join(order, ",") != wantOrder {
		t.Fatalf("unexpected receiver order: %v (want %s)", order, wantOrder)
	}

	fourth := write("org-a", "helpdesk.create")
	webhookExec(t, db, "UPDATE organization_members SET role='member' WHERE organization_id='org-a' AND account_id='admin'")
	state(fourth, "cancelled", 0, 0)
	write("org-a", "helpdesk.create")
	deliver(restarted, false)
	var jobs int
	if err := db.QueryRow("SELECT COUNT(*) FROM organization_webhook_deliveries").Scan(&jobs); err != nil || jobs != 5 {
		t.Fatalf("scope, tenant or revoked destination received work: %d, %v", jobs, err)
	}
}
