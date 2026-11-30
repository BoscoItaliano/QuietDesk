package auth

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

func TestNonceLedgerSharesModesAndExpiresAfterRestart(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	now := time.Unix(1764460800, 7)
	headers := nonceFixture()
	first := nonceGuard(t, dir, now, true)
	if err := first.admitNonce(ctx, headers, now, &first.bootstrap, nil); err != nil {
		t.Fatal(err)
	}
	if err := first.DB.Close(); err != nil {
		t.Fatal(err)
	}

	second := nonceGuard(t, dir, now, false)
	beforeExpiry := now.Add(wire.RequestNonceLifetime - time.Nanosecond)
	err := second.admitNonce(ctx, headers, beforeExpiry, &second.registered, func() error {
		t.Error("durable duplicate reached the rate gate")
		return Limited(1)
	})
	checkNonceFailure(t, err, wire.CodeBadSignature)

	expiry := now.Add(wire.RequestNonceLifetime)
	if err := second.admitNonce(ctx, headers, expiry, &second.registered, func() error { return nil }); err != nil {
		t.Fatalf("exact row expiry did not permit a new reservation: %v", err)
	}
	third := nonceGuard(t, dir, expiry, false)
	err = third.admitNonce(ctx, headers, expiry, &third.bootstrap, nil)
	checkNonceFailure(t, err, wire.CodeBadSignature)
	var length int
	var until int64
	if err := third.DB.QueryRowContext(ctx, "SELECT length(digest),expires_ns FROM request_nonces").Scan(&length, &until); err != nil {
		t.Fatal(err)
	}
	if length != 32 || until != expiry.Add(wire.RequestNonceLifetime).UnixNano() {
		t.Fatal("ledger did not store only the fixed-size digest with its renewed deadline")
	}
}

func TestNonceLedgerAdmitsOneConcurrentReservationAcrossGuards(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1764460800, 0)
	first := nonceGuard(t, dir, now, true)
	second := nonceGuard(t, dir, now, false)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, guard := range []*Guard{first, second} {
		go func() {
			<-start
			results <- guard.admitNonce(t.Context(), nonceFixture(), now, &guard.registered, func() error { return nil })
		}()
	}
	close(start)
	admitted := 0
	for range 2 {
		if err := <-results; err == nil {
			admitted++
		} else {
			checkNonceFailure(t, err, wire.CodeBadSignature)
		}
	}
	if admitted != 1 {
		t.Fatalf("unique durable row admitted %d reservations", admitted)
	}
}

func TestNonceLedgerReleasesRateDeniedAndFailedReservations(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	now := time.Unix(1764460800, 0)
	headers := nonceFixture()
	g := nonceGuard(t, dir, now, true)
	err := g.admitNonce(ctx, headers, now, &g.registered, func() error { return Limited(1) })
	checkNonceFailure(t, err, wire.CodeRateLimited)
	var persisted int
	if err := g.DB.QueryRowContext(ctx, "SELECT count(*) FROM request_nonces").Scan(&persisted); err != nil || persisted != 0 {
		t.Fatalf("rate-limited request reserved a durable row: %d (%v)", persisted, err)
	}

	if err := g.DB.Close(); err != nil {
		t.Fatal(err)
	}
	if err := g.admitNonce(ctx, headers, now, &g.bootstrap, nil); err == nil {
		t.Fatal("unavailable nonce ledger admitted a request")
	}
	g.DB = openNonceStore(t, dir, false)
	if err := g.admitNonce(ctx, headers, now, &g.registered, func() error { return nil }); err != nil {
		t.Fatalf("unsuccessful verification left its in-memory reservation behind: %v", err)
	}
}

func nonceFixture() wire.RequestHeaders {
	return wire.RequestHeaders{Device: "d408352a-0c30-46e0-b7f1-18979936f124", Nonce: "AAAAAAAAAAAAAAAB"}
}

func nonceGuard(t *testing.T, directory string, now time.Time, initialize bool) *Guard {
	t.Helper()
	c := clock.Func(func() time.Time { return now })
	return NewGuard(openNonceStore(t, directory, initialize), c, ratelimit.New(c), httpx.ProxyPolicy{})
}

func openNonceStore(t *testing.T, directory string, initialize bool) *sql.DB {
	t.Helper()
	db, err := store.Open(t.Context(), directory, initialize)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func checkNonceFailure(t *testing.T, err error, expected wire.ErrorCode) {
	t.Helper()
	var failure Failure
	if !errors.As(err, &failure) || failure.Response.Error.Code != expected {
		t.Fatalf("expected %s, got %v", expected, err)
	}
}
