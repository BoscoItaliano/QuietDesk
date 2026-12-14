package events

import (
	"testing"
	"time"

	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/store"
)

func TestCommittedDeviceWakeIsScopedAndRepeatable(t *testing.T) {
	db, err := store.Open(t.Context(), t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, clock.Func(time.Now))
	host, leave := s.subscribe("host", "target")
	second, leaveSecond := s.subscribe("host", "target")
	defer leaveSecond()
	sibling, leaveSibling := s.subscribe("host", "other")
	defer leaveSibling()
	viewer, leaveViewer := s.subscribe("viewer", "target")
	defer leaveViewer()
	if host != second {
		t.Fatal("polls for the same device must share a notification")
	}
	leave()
	for range 2 {
		s.mu.Lock()
		waiting, otherDevice, otherAccount := second.changed, sibling.changed, viewer.changed
		s.mu.Unlock()
		s.WakeDevice("host", "target")
		select {
		case <-waiting:
		default:
			t.Fatal("committed session did not wake the remaining host poll")
		}
		select {
		case <-otherDevice:
			t.Fatal("woke a different device")
		case <-otherAccount:
			t.Fatal("woke a different account")
		default:
		}
	}
}
