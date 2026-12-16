package lines

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/lineprovider"
	"quietdesk/server/internal/store"
)

const (
	testHeadscaleKey  = "synthetic-personal-headscale-management-key"
	testHeadscaleUser = "synthetic-personal-headscale-owner"
	testOAuthID       = "synthetic-personal-oauth-id"
	testOAuthSecret   = "synthetic-personal-oauth-secret"
	testOAuthTag      = "tag:synthetic-personal-tag"
	testSharedKey     = "synthetic-personal-shared-preauth-key"
	testIssuedKey     = "synthetic-personal-new-preauth-key"
)

func personalFixture(t *testing.T) (*Service, *sql.DB, auth.Actor, auth.Actor) {
	t.Helper()
	s, db := serviceFixture(t)
	owner, outsider := addDevice(t, db, 111), addDevice(t, db, 222)
	if err := config.Update(t.Context(), db, func(settings *config.Settings) error {
		settings.PersonalLines = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s, db, owner, outsider
}

func personalInput(kind, enrollment string, expiry int64) PersonalInput {
	input := PersonalInput{Kind: kind, Enrollment: enrollment, Name: "Fixture personal line"}
	if kind == PersonalHeadscale {
		input.ControlURL = "https://personal.example.test/"
	}
	switch enrollment {
	case managed:
		input.ManagedConsent = true
		if kind == PersonalHeadscale {
			input.APIKey, input.User = testHeadscaleKey, testHeadscaleUser
		} else {
			input.ClientID, input.ClientSecret, input.Tags = testOAuthID, testOAuthSecret, []string{"TAG:Synthetic-Personal-Tag"}
		}
	case sharedKey:
		input.SharedKey, input.CredentialExpiresAt = testSharedKey, &expiry
	}
	return input
}

func requirePersonalFailure(t *testing.T, err error, code wire.ErrorCode) auth.Failure {
	t.Helper()
	var failure auth.Failure
	if !errors.As(err, &failure) || failure.Response.Error.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
	return failure
}

func onlyPersonalLine(t *testing.T, s *Service, account string) PersonalLine {
	t.Helper()
	reply, err := s.ListPersonal(t.Context(), account)
	if err != nil || len(reply.Lines) != 1 {
		t.Fatalf("expected one owned line, got %d (%v)", len(reply.Lines), err)
	}
	return reply.Lines[0]
}

func TestPersonalEnrollmentCombinations(t *testing.T) {
	for _, kind := range []string{PersonalHeadscale, PersonalTailscale} {
		for _, mode := range []string{interactive, sharedKey, managed} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				s, db, owner, outsider := personalFixture(t)
				now := s.clock.Now().Unix()
				issued, revoked := 0, 0
				s.issuePersonalKey = func(_ context.Context, cfg lineprovider.Config, _ []netip.Prefix) (lineprovider.Lease, error) {
					issued++
					if cfg.Kind != kind {
						t.Fatal("wrong provider")
					}
					switch kind {
					case PersonalHeadscale:
						if cfg.ControlURL != "https://personal.example.test" || cfg.APIKey != testHeadscaleKey || cfg.User != testHeadscaleUser {
							t.Fatal("Headscale credentials were not restored")
						}
					case PersonalTailscale:
						if cfg.ControlURL != "" || cfg.ClientID != testOAuthID || cfg.ClientSecret != testOAuthSecret ||
							!slices.Equal(cfg.Tags, []string{testOAuthTag}) {
							t.Fatal("Tailscale credentials were not restored")
						}
					}
					return lineprovider.Lease{Key: testIssuedKey, ExpiresAt: now + 600}, nil
				}
				s.revokePersonalKey = func(_ context.Context, _ lineprovider.Config, _ []netip.Prefix, lease lineprovider.Lease) error {
					if lease.Key != testIssuedKey {
						t.Fatal("wrong validation key revoked")
					}
					revoked++
					return nil
				}
				input := personalInput(kind, mode, now+1200)
				webActor := auth.Actor{AccountID: owner.AccountID}
				if err := s.PutPersonal(t.Context(), webActor, input); err != nil {
					t.Fatal(err)
				}
				if mode == managed && (issued != 1 || revoked != 1) {
					t.Fatal("managed save must issue and revoke before persistence")
				}
				line := onlyPersonalLine(t, s, owner.AccountID)
				if !wire.ValidLineID(line.ID) || !line.Available || !line.Enabled || line.Configured != (mode != interactive) ||
					line.Priority != 10 || (line.CredentialExpiresAt != nil) != (mode == sharedKey) {
					t.Fatalf("invalid personal metadata for %s/%s", kind, mode)
				}
				var ciphertext []byte
				if err := db.QueryRowContext(t.Context(), "SELECT secret FROM account_lines WHERE id=?", line.ID).Scan(&ciphertext); err != nil {
					t.Fatal(err)
				}
				if mode == interactive && ciphertext != nil || mode != interactive && len(ciphertext) < 30 {
					t.Fatal("incorrect credential storage for enrollment method")
				}
				if mode != interactive {
					if _, err := s.cipher.Open(ciphertext, personalAAD(outsider.AccountID, line.ID)); err == nil {
						t.Fatal("ciphertext authenticated under another owner")
					}
				}
				bound, err := s.List(t.Context(), owner)
				if err != nil || len(bound.Lines) != 2 || bound.Lines[0].ID != Platform || bound.Lines[1].ID != line.ID ||
					(bound.Lines[1].CredentialExpiresAt != nil) != (mode == sharedKey) {
					t.Fatal("owned signed list did not include the personal line")
				}
				other, err := s.List(t.Context(), outsider)
				if err != nil || len(other.Lines) != 1 || other.Lines[0].ID != Platform {
					t.Fatal("foreign account could see the personal line")
				}
				_, err = s.EnrollPersonal(t.Context(), outsider, line.ID)
				requirePersonalFailure(t, err, wire.CodeNotFound)
				result, err := s.EnrollPersonal(t.Context(), owner, line.ID)
				if err != nil {
					t.Fatal(err)
				}
				switch mode {
				case interactive:
					if result != (wire.LineEnrollResponse{Mode: "interactive"}) || issued != 0 || revoked != 0 {
						t.Fatal("interactive mode unexpectedly exchanged credentials")
					}
				case sharedKey:
					if result.Mode != "authKey" || result.AuthKey != testSharedKey || result.ExpiresAt != now+1200 || issued != 0 || revoked != 0 {
						t.Fatal("shared enrollment result is incorrect")
					}
				case managed:
					if result.Mode != "authKey" || result.AuthKey != testIssuedKey || result.ExpiresAt != now+600 || issued != 2 || revoked != 1 {
						t.Fatal("managed enrollment result is incorrect")
					}
				}
				states, err := json.Marshal([]any{line, bound})
				if err != nil {
					t.Fatal(err)
				}
				var journal sql.NullString
				if err := db.QueryRowContext(t.Context(), "SELECT group_concat(action || detail_json) FROM audit").Scan(&journal); err != nil {
					t.Fatal(err)
				}
				if mode == managed && strings.Count(journal.String, "personal.line.issue") != 2 {
					t.Fatal("both provider issuances must be audited")
				}
				for _, secret := range []string{testHeadscaleKey, testHeadscaleUser, testOAuthID, testOAuthSecret, testOAuthTag, testSharedKey, testIssuedKey} {
					if bytes.Contains(ciphertext, []byte(secret)) || bytes.Contains(states, []byte(secret)) || strings.Contains(journal.String, secret) {
						t.Fatal("sensitive material leaked beyond the enrollment response")
					}
				}
			})
		}
	}
}

func TestPersonalWriteAuthorizationPolicyAndEvents(t *testing.T) {
	s, db, owner, outsider := personalFixture(t)
	ctx := t.Context()
	mustExec := func(change string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, change, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec("UPDATE accounts SET role='superadmin' WHERE id=?", owner.AccountID)
	mustExec("UPDATE accounts SET role='admin' WHERE id=?", outsider.AccountID)
	requirePersonalFailure(t, s.SetPersonalPolicy(ctx, outsider, false, nil), wire.CodeNotAllowed)
	requirePersonalFailure(t, s.SetPersonalPolicy(ctx, owner, true, []string{"*.personal.example.test"}), wire.CodeBadRequest)
	if err := s.SetPersonalPolicy(ctx, owner, true, []string{"10.1.2.3", "fd00:abcd::123/64", "10.1.2.3/32"}); err != nil {
		t.Fatal(err)
	}
	settings, err := config.Read(ctx, db)
	if err != nil || !slices.Equal(settings.PersonalLineAllowlist, []string{"10.1.2.3/32", "fd00:abcd::/64"}) {
		t.Fatal("superadmin policy did not persist canonical ranges")
	}
	input := personalInput(PersonalHeadscale, sharedKey, s.clock.Now().Add(time.Hour).Unix())
	if err := s.PutPersonal(ctx, owner, input); err != nil {
		t.Fatal(err)
	}
	requirePersonalFailure(t, s.PutPersonal(ctx, owner, input), wire.CodeBadRequest)
	line := onlyPersonalLine(t, s, owner.AccountID)
	input.ID = line.ID
	requirePersonalFailure(t, s.PutPersonal(ctx, outsider, input), wire.CodeNotFound)
	requirePersonalFailure(t, s.SetPersonalEnabled(ctx, outsider, line.ID, false), wire.CodeNotFound)
	requirePersonalFailure(t, s.DeletePersonal(ctx, outsider, line.ID), wire.CodeNotFound)
	err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET perms_json='{"personalLines":false,"platformNetwork":false}' WHERE id=?`, owner.AccountID); err != nil {
			return err
		}
		return s.LinePermissionsChanged(ctx, tx, owner.AccountID, true, true)
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx, owner)
	if err != nil || len(list.Lines) != 2 || list.Lines[0].Reason != "disabled" || list.Lines[1].Reason != "disabled" || list.Lines[1].Available {
		t.Fatal("personal metadata and platform behavior did not reflect permissions")
	}
	requirePersonalFailure(t, s.PutPersonal(ctx, owner, personalInput(PersonalTailscale, interactive, 0)), wire.CodeNotAllowed)
	_, err = s.EnrollPersonal(ctx, owner, line.ID)
	requirePersonalFailure(t, err, wire.CodeLineUnavailable)
	if err := s.SetPersonalEnabled(ctx, owner, line.ID, false); err != nil {
		t.Fatal(err)
	}
	requirePersonalFailure(t, s.SetPersonalEnabled(ctx, owner, line.ID, true), wire.CodeNotAllowed)
	if err := s.DeletePersonal(ctx, owner, line.ID); err != nil {
		t.Fatal(err)
	}
	var ownEvents, foreignEvents int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE account_id=? AND device_uuid IS NULL),
		count(*) FILTER (WHERE account_id=?) FROM events WHERE type='lines.changed'`, owner.AccountID, outsider.AccountID).Scan(&ownEvents, &foreignEvents); err != nil {
		t.Fatal(err)
	}
	if ownEvents != 4 || foreignEvents != 0 {
		t.Fatalf("wrong event recipients: owner=%d foreign=%d", ownEvents, foreignEvents)
	}
}

func TestPersonalManagedValidationFailuresDoNotPersist(t *testing.T) {
	s, db, owner, _ := personalFixture(t)
	input := personalInput(PersonalTailscale, managed, 0)
	ctx := t.Context()
	input.ManagedConsent = false
	requirePersonalFailure(t, s.PutPersonal(ctx, owner, input), wire.CodeBadRequest)
	input.ManagedConsent = true
	s.issuePersonalKey = func(context.Context, lineprovider.Config, []netip.Prefix) (lineprovider.Lease, error) {
		return lineprovider.Lease{}, errors.New("OAuth 权限不足")
	}
	failure := requirePersonalFailure(t, s.PutPersonal(ctx, owner, input), wire.CodeUpstreamError)
	if !strings.Contains(failure.Response.Error.Message, "OAuth 权限不足") {
		t.Fatal("missing sanitized provider diagnostic")
	}
	s.issuePersonalKey = func(context.Context, lineprovider.Config, []netip.Prefix) (lineprovider.Lease, error) {
		return lineprovider.Lease{Key: testIssuedKey}, nil
	}
	s.revokePersonalKey = func(context.Context, lineprovider.Config, []netip.Prefix, lineprovider.Lease) error {
		return errors.New("上游拒绝作废操作")
	}
	failure = requirePersonalFailure(t, s.PutPersonal(ctx, owner, input), wire.CodeUpstreamError)
	if !strings.Contains(failure.Response.Error.Message, "上游拒绝作废操作") {
		t.Fatal("missing sanitized revoke diagnostic")
	}
	var rows int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM account_lines").Scan(&rows); err != nil || rows != 0 {
		t.Fatal("failed validation changed the database")
	}
}

func TestPersonalSharedExpiryAndCredentialReplacement(t *testing.T) {
	s, _, owner, _ := personalFixture(t)
	now := s.clock.Now()
	s.clock = clock.Func(func() time.Time { return now })
	input := personalInput(PersonalHeadscale, sharedKey, now.Add(time.Hour).Unix())
	ctx := t.Context()
	if err := s.PutPersonal(ctx, owner, input); err != nil {
		t.Fatal(err)
	}
	line := onlyPersonalLine(t, s, owner.AccountID)
	input.ID, input.SharedKey, input.CredentialExpiresAt = line.ID, "", nil
	input.Name = "Renamed line"
	if err := s.PutPersonal(ctx, owner, input); err != nil {
		t.Fatal(err)
	}
	input.ControlURL = "https://other.example.test"
	requirePersonalFailure(t, s.PutPersonal(ctx, owner, input), wire.CodeBadRequest)
	now = now.Add(2 * time.Hour)
	line = onlyPersonalLine(t, s, owner.AccountID)
	if line.Available || line.Reason != "credential_expired" {
		t.Fatal("expired credentials left the line available")
	}
	_, err := s.EnrollPersonal(ctx, owner, line.ID)
	requirePersonalFailure(t, err, wire.CodeLineUnavailable)
}

func TestPersonalConcurrentPolicyChangeReclaimsIssuedCredential(t *testing.T) {
	s, db, owner, _ := personalFixture(t)
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, "UPDATE accounts SET role='superadmin' WHERE id=?", owner.AccountID); err != nil {
		t.Fatal(err)
	}
	started, issue := make(chan struct{}), make(chan struct{})
	cancelled := false
	t.Cleanup(func() {
		if !cancelled {
			close(issue)
		}
	})
	issued := 0
	reclaimed := make(chan string, 2)
	s.issuePersonalKey = func(ctx context.Context, _ lineprovider.Config, _ []netip.Prefix) (lineprovider.Lease, error) {
		issued++
		if issued == 2 {
			close(started)
			select {
			case <-issue:
			case <-ctx.Done():
				return lineprovider.Lease{}, ctx.Err()
			}
		}
		return lineprovider.Lease{Key: fmt.Sprintf("%s-%d", testIssuedKey, issued), ExpiresAt: s.clock.Now().Add(time.Minute).Unix()}, nil
	}
	s.revokePersonalKey = func(_ context.Context, _ lineprovider.Config, _ []netip.Prefix, lease lineprovider.Lease) error {
		reclaimed <- lease.Key
		return nil
	}
	if err := s.PutPersonal(ctx, owner, personalInput(PersonalHeadscale, managed, 0)); err != nil {
		t.Fatal(err)
	}
	if <-reclaimed != testIssuedKey+"-1" {
		t.Fatal("wrong validation key")
	}
	line := onlyPersonalLine(t, s, owner.AccountID)
	type outcome struct {
		response wire.LineEnrollResponse
		err      error
	}
	result := make(chan outcome, 1)
	enrollCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	go func() {
		response, err := s.EnrollPersonal(enrollCtx, owner, line.ID)
		result <- outcome{response, err}
	}()
	select {
	case <-started:
	case <-enrollCtx.Done():
		t.Fatal("provider was not called")
	}
	if err := s.SetPersonalPolicy(ctx, owner, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPersonalPolicy(ctx, owner, true, nil); err != nil {
		t.Fatal(err)
	}
	close(issue)
	cancelled = true
	attempt := <-result
	requirePersonalFailure(t, attempt.err, wire.CodeLineUnavailable)
	if attempt.response.AuthKey != "" {
		t.Fatal("stale managed key was delivered")
	}
	select {
	case key := <-reclaimed:
		if key != testIssuedKey+"-2" {
			t.Fatal("wrong stale key revoked")
		}
	default:
		t.Fatal("stale managed key was not reclaimed")
	}
}

func TestPersonalMigrationCascadesAccountLines(t *testing.T) {
	s, db, owner, _ := personalFixture(t)
	if err := s.PutPersonal(t.Context(), owner, personalInput(PersonalHeadscale, interactive, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "DELETE FROM accounts WHERE id=?", owner.AccountID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM account_lines").Scan(&count); err != nil || count != 0 {
		t.Fatal("removed account left a line")
	}
}
