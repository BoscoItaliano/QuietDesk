package lines

import (
	"errors"
	"net/netip"
	"testing"
)

func TestPolicyJournalPromotesReadBackBeforeStagingNextWrite(t *testing.T) {
	s, db := serviceFixture(t)
	head := fakeInstance(t)
	item := install(t, s, head, 4, 8)
	owner := addDevice(t, db, 1)
	enroll(t, s, owner)
	users, err := s.userNames(t.Context(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	base := makePolicy(Explicit, users, nil)
	grant := Grant{ID: "fixture", Source: netip.MustParseAddr("100.64.0.2"), Target: netip.MustParseAddr("100.64.0.3"), Port: 5908}
	accepted := makePolicy(Explicit, users, []Grant{grant})
	grant.Port = 5909
	next := makePolicy(Explicit, users, []Grant{grant})
	if err := s.stagePolicy(t.Context(), item.ID, policyHash(base), policyHash(accepted)); err != nil {
		t.Fatal(err)
	}
	head.SetForeignPolicy(accepted)
	if err := s.stagePolicy(t.Context(), item.ID, policyHash(accepted), policyHash(next)); err != nil {
		t.Fatal(err)
	}
	// The process stopped before sending the staged write. The new writer must recognize the current document.
	restarted := New(t.Context(), db, s.cipher, s.clock, s.events)
	if _, err := restarted.applyPolicy(t.Context(), item.ID, nil); err != nil {
		t.Fatal(err)
	}
	if head.Policy() != base {
		t.Fatal("restart did not revoke the temporary authorization")
	}
	stored, err := instance(t.Context(), db, item.ID)
	if err != nil || stored.policyPendingHash != "" || stored.policyHash != policyHash(base) {
		t.Fatal("the finished policy did not clear pending state")
	}
	foreign := `{"acls":[{"action":"accept","src":["*"],"dst":["*:1234"]}]}`
	head.SetForeignPolicy(foreign)
	if _, err := restarted.applyPolicy(t.Context(), item.ID, nil); !errors.Is(err, ErrPolicyConfirmation) || head.Policy() != foreign {
		t.Fatal("restart took ownership of a foreign policy")
	}
}

func TestAcknowledgedVersionDoesNotImplyRemovedGrant(t *testing.T) {
	s, db := serviceFixture(t)
	head := fakeInstance(t)
	item := install(t, s, head, 4, 8)
	enroll(t, s, addDevice(t, db, 1))
	grant := Grant{ID: "fixture", Source: netip.MustParseAddr("100.64.0.2"), Target: netip.MustParseAddr("100.64.0.3"), Port: 5908}
	version, err := s.SetGrants(t.Context(), item.ID, []Grant{grant})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WaitForPolicy(t.Context(), item.ID, version); err != nil || !s.SessionGrantApplied(item.ID, grant.ID) {
		t.Fatal("applied policy did not record the actual grant", err)
	}
	newer, err := s.SetGrants(t.Context(), item.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WaitForPolicy(t.Context(), item.ID, newer); err != nil {
		t.Fatal(err)
	}
	if err := s.WaitForPolicy(t.Context(), item.ID, version); err != nil || s.SessionGrantApplied(item.ID, grant.ID) {
		t.Fatal("a replaced grant appeared live merely because its version was acknowledged")
	}
}
