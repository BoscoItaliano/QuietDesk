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
