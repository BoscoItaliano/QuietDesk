package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"quietdesk/account/wire"
)

func TestDirectoryWakeRetriesCreateAndKeepsSentDistinctFromOnline(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	b := &Bridge{wakeAttempts: map[string]ownerWakeAttempt{}}
	machine, key := directoryUUID(), ""
	job := wire.WakeJob{ID: directoryUUID(), Target: machine, State: wire.WakePending}
	create := wire.WakeOwnerRequest{Action: wire.WakeCreate, Machine: machine}
	createCalls := 0
	var errLost = errors.New("synthetic lost creation response")
	server := func(_ context.Context, req wire.WakeOwnerRequest) (wire.WakeOwnerReply, error) {
		switch req.Action {
		case wire.WakeCreate:
			createCalls++
			if key == "" {
				key = req.Key
				return wire.WakeOwnerReply{}, errLost
			}
			if req.Key != key || req.Machine != machine {
				t.Fatal("lost receipt changed the write identity")
			}
		case wire.WakeInspect:
			if req.ID != job.ID {
				t.Fatal("refresh did not follow the original job")
			}
		default:
			t.Fatalf("unexpected owner action: %+v", req)
		}
		current := job
		return wire.WakeOwnerReply{Job: &current}, nil
	}
	if _, err := b.updateWake(ctx, ctx, server, create); !errors.Is(err, errLost) {
		t.Fatalf("first request: %v", err)
	}
	if reply, err := b.updateWake(ctx, ctx, server, create); err != nil || reply.Job == nil || reply.Job.State != wire.WakePending {
		t.Fatalf("retry: %+v, %v", reply, err)
	}
	job.State, job.SentAt = wire.WakeTimedOut, 42
	if reply, err := b.updateWake(ctx, ctx, server, create); err != nil || createCalls != 2 ||
		!strings.Contains(reply.Status, "已代发") || !strings.Contains(reply.Status, "上线超时") {
		t.Fatalf("repeat click should inspect the original job with its actual dispatch outcome: %+v, %v", reply, err)
	}
	stop()
	if _, err := b.updateWake(t.Context(), ctx, server, create); err == nil || createCalls != 2 {
		t.Fatal("retired login could still submit a wake job")
	}
}
