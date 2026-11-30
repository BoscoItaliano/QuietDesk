package kernel

import (
	"testing"
	"time"

	"quietdesk/account/wire"
)

func syncTestLineExpiry(t *testing.T, k *Kernel, lines []wire.Line, now time.Time) {
	t.Helper()
	k.mu.Lock()
	err := k.syncLineExpiryNoticesLocked(lines, now)
	k.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLineExpiryNoticeLifecycleAcrossDismissalAndRestart(t *testing.T) {
	f := newKernelFixture(t)
	k, options := f.open(t)
	fixtureLogin(t, f, k, 1)
	k.client.updateTime(f.clock.Now().Add(3 * time.Hour))
	now := k.client.now()
	expiry := now.Add(lineExpiryWindow + time.Second).Unix()
	line := wire.Line{ID: "ln_expirylane01", Kind: "headscale", Name: "合成线路",
		Enrollment: "shared_key", Available: true, CredentialExpiresAt: &expiry}
	lines := []wire.Line{line}

	syncTestLineExpiry(t, k, lines, now)
	if len(k.Snapshot().Notices) != 0 {
		t.Fatal("expiry beyond seven corrected days prompted too early")
	}
	now = now.Add(time.Second)
	syncTestLineExpiry(t, k, lines, now)
	syncTestLineExpiry(t, k, lines, now)
	issued := k.Snapshot().Notices
	if len(issued) != 1 || issued[0].Type != "lineExpiring" || issued[0].Line != line.ID ||
		issued[0].At != now.Unix() {
		t.Fatalf("seven-day threshold did not produce one line notice at the corrected time: %#v", issued)
	}
	if err := k.DismissNotice(issued[0].ID); err != nil {
		t.Fatal(err)
	}
	k.Close()

	reopened, err := Open(options)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.Snapshot().Phase != LoggedIn {
		t.Fatal("encrypted restart did not restore the signed-in account")
	}
	syncTestLineExpiry(t, reopened, lines, now)
	if len(reopened.Snapshot().Notices) != 0 {
		t.Fatal("dismissed notice reappeared after restart with the same expiry")
	}

	replacement := now.Add(6 * 24 * time.Hour).Unix()
	lines[0].CredentialExpiresAt = &replacement
	syncTestLineExpiry(t, reopened, lines, now)
	notices := reopened.Snapshot().Notices
	if len(notices) != 1 || notices[0].ID == issued[0].ID || notices[0].Line != line.ID {
		t.Fatal("replacement expiry did not get its own notice")
	}

	newReplacement := now.Add(5 * 24 * time.Hour).Unix()
	lines[0].CredentialExpiresAt = &newReplacement
	syncTestLineExpiry(t, reopened, lines, now)
	next := reopened.Snapshot().Notices
	if len(next) != 1 || next[0].ID == notices[0].ID {
		t.Fatal("the old visible notice survived a replacement")
	}

	syncTestLineExpiry(t, reopened, nil, now)
	if len(reopened.Snapshot().Notices) != 0 {
		t.Fatal("removed line kept its notice")
	}
	syncTestLineExpiry(t, reopened, lines, now)
	if len(reopened.Snapshot().Notices) != 1 {
		t.Fatal("removed line kept its deduplication marker")
	}
	syncTestLineExpiry(t, reopened, lines, time.Unix(newReplacement, 0))
	if len(reopened.Snapshot().Notices) != 0 {
		t.Fatal("the advance notice remained after the credential expired")
	}
	if err := reopened.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	onDisk, err := reopened.store.load()
	if err != nil || len(onDisk.LineExpiryNotified) != 0 || len(onDisk.Notices) != 0 {
		t.Fatal("sign-out retained personal-line expiry state")
	}
}

func TestLineExpiryNoticeCommitsBeforePublication(t *testing.T) {
	f := newKernelFixture(t)
	k, _ := f.open(t)
	fixtureLogin(t, f, k, 1)

	now := f.clock.Now()
	expiry := now.Add(time.Hour).Unix()
	lines := []wire.Line{{ID: "ln_expirylane02", Name: "合成线路", Enrollment: "shared_key", CredentialExpiresAt: &expiry}}

	k.mu.Lock()
	random := k.store.random
	k.store.random = failingEntropy{}
	err := k.syncLineExpiryNoticesLocked(lines, now)
	k.store.random = random
	remembered := len(k.state.LineExpiryNotified)
	k.mu.Unlock()
	if err == nil || remembered != 0 || len(k.Snapshot().Notices) != 0 {
		t.Fatal("failed encrypted write partly published the expiry update")
	}

	syncTestLineExpiry(t, k, lines, now)
	if len(k.Snapshot().Notices) != 1 {
		t.Fatal("expiry update could not be retried after storage recovered")
	}
}

func TestLineSnapshotExpiryDoesNotAliasKernelState(t *testing.T) {
	f := newKernelFixture(t)
	k, _ := f.open(t)
	fixtureLogin(t, f, k, 1)

	expiry := f.clock.Now().Add(time.Hour).Unix()
	k.mu.Lock()
	k.lineViews = []LineSnapshot{{ID: "ln_expirylane03", ControlURL: "https://lines.example.test", CredentialExpiresAt: &expiry}}
	k.refreshLocked()
	k.mu.Unlock()

	first := k.Snapshot()
	if len(first.Lines) != 1 || first.Lines[0].CredentialExpiresAt == nil {
		t.Fatal("line snapshot did not include expiry")
	}
	*first.Lines[0].CredentialExpiresAt = expiry - 1
	second := k.Snapshot()
	if second.Rev != first.Rev || len(second.Lines) != 1 || second.Lines[0].CredentialExpiresAt == nil ||
		*second.Lines[0].CredentialExpiresAt != expiry ||
		second.Lines[0].ControlURL != "https://lines.example.test" {
		t.Fatal("changing a result modified the underlying line snapshot")
	}
}
