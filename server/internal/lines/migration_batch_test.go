package lines

import (
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/server/internal/clock"
)

func TestMigrationBatchResumesAndExpiresUnreportedOldNodes(t *testing.T) {
	s, db := serviceFixture(t)
	ctx := t.Context()
	var epoch atomic.Int64
	epoch.Store(time.Now().Unix())
	s.clock = clock.Func(func() time.Time { return time.Unix(epoch.Load(), 0) })
	first, second := addDevice(t, db, 20), addDevice(t, db, 21)
	head := fakeInstance(t)
	source := install(t, s, head, 10, 12)
	enroll(t, s, first)
	enroll(t, s, second)
	firstAssignment, err := readAssignment(ctx, db, first.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	head.AddNode(firstAssignment.userName, "qd-100000020", "100.64.0.36")
	target := install(t, s, fakeInstance(t), 2, 12)
	if err := s.SetDrain(ctx, source.ID, true); err != nil {
		t.Fatal(err)
	}
	if id, err := s.QueueMigrationBatch(ctx, source.ID, target.ID); err != nil || id == 0 {
		t.Fatalf("could not queue the batch: %d %v", id, err)
	}
	if _, err := s.QueueMigrationBatch(ctx, source.ID, target.ID); err == nil {
		t.Fatal("duplicated a pending source batch")
	}
	if committed, err := s.Migrate(ctx, first.AccountID, source.ID, target.ID); err != nil || !committed {
		t.Fatalf("migrate before simulated interruption: %t %v", committed, err)
	}
	for range 3 {
		if err := s.processMigrationBatch(ctx); err != nil {
			t.Fatal(err)
		}
	}
	batches, err := s.MigrationBatches(ctx)
	if err != nil || len(batches) != 1 || batches[0].Pending != 0 || batches[0].Moved != 2 || batches[0].Failed != 0 {
		t.Fatalf("batch lost an already committed member or did not process the next one: %+v %v", batches, err)
	}
	if err := s.Clean(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, nodes, _ := head.Stats(); nodes != 1 {
		t.Fatal("source cleanup discarded an offline node before the deadline")
	}
	epoch.Add(int64(migrationWindow / time.Second))
	if err := s.Clean(ctx); err != nil {
		t.Fatal(err)
	}
	if users, _, nodes, _ := head.Stats(); users != 0 || nodes != 0 {
		t.Fatalf("cleanup after deadline left %d users and %d nodes in the source", users, nodes)
	}
}

func TestPublicNetworkExpansionAndRollback(t *testing.T) {
	s, db := serviceFixture(t)
	ctx := t.Context()
	first, second, third := addDevice(t, db, 30), addDevice(t, db, 31), addDevice(t, db, 32)
	source := install(t, s, fakeInstance(t), 1, 8)
	enroll(t, s, first)
	if result, err := s.List(ctx, second); err != nil || result.Lines[0].Reason != "capacity" {
		t.Fatalf("full source did not report capacity: %+v (%v)", result, err)
	}
	target := install(t, s, fakeInstance(t), 2, 8)
	if err := s.SetDrain(ctx, source.ID, true); err != nil {
		t.Fatal(err)
	}
	assertAssignment := func(account, instance string) {
		t.Helper()
		a, err := readAssignment(ctx, db, account)
		if err != nil || a.instance != instance {
			t.Fatalf("unexpected assignment: %+v (%v)", a, err)
		}
	}
	enroll(t, s, second)
	assertAssignment(first.AccountID, source.ID)
	assertAssignment(second.AccountID, target.ID)
	if ok, err := s.Migrate(ctx, first.AccountID, source.ID, target.ID); !ok || err != nil {
		t.Fatalf("migration failed: committed=%t (%v)", ok, err)
	}
	assertAssignment(first.AccountID, target.ID)
	if result, err := s.List(ctx, third); err != nil || result.Lines[0].Reason != "capacity" {
		t.Fatalf("full destination did not report capacity: %+v (%v)", result, err)
	}
	if ok, err := s.Rollback(ctx, first.AccountID); !ok || err != nil {
		t.Fatalf("rollback failed: committed=%t (%v)", ok, err)
	}
	assertAssignment(first.AccountID, source.ID)
	assertAssignment(second.AccountID, target.ID)
	enroll(t, s, third)
	assertAssignment(third.AccountID, target.ID)
	t.Log("two Headscale API doubles: capacity, drain, migration, rollback and released slot verified")
}
