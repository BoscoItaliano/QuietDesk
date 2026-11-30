package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/ratelimit"
	"quietdesk/server/internal/store"
)

func TestBootstrapReplayCapacityCannotStarveAnEnrolledDevice(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Unix(1764460800, 0)
	c := clock.Func(func() time.Time { return now })
	g := NewGuard(db, c, ratelimit.New(c), httpx.ProxyPolicy{})
	g.bootstrap.capacity = 1
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const bootstrapID = "d408352a-0c30-46e0-b7f1-18979936f124"
	const registeredID = "3314e43c-df1a-416b-a83f-b91e3e17ea8f"
	signed := func(path, identity string) *http.Request {
		t.Helper()
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		headers, err := wire.SignRequest(request.Method, request.RequestURI, identity, nil, key, now)
		if err != nil {
			t.Fatal(err)
		}
		headers.Set(request.Header)
		return request
	}
	if err := g.VerifyBootstrap(signed("/auth/login", bootstrapID), nil, bootstrapID, public); err != nil {
		t.Fatal(err)
	}
	err = g.VerifyBootstrap(signed("/auth/login", bootstrapID), nil, bootstrapID, public)
	recorder := httptest.NewRecorder()
	if !Reply(recorder, err) || recorder.Code != http.StatusServiceUnavailable {
		t.Fatal("test did not fill the bootstrap nonce store")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
		VALUES('account','fixture','Fixture','unused',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
		VALUES(?,'account',123456789,'Fixture','macos','','0.8.0','',?,'[]',0)`, registeredID, []byte(public)); err != nil {
		t.Fatal(err)
	}
	handler := g.Device(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := DeviceActor(r.Context())
		if !ok || actor.AccountID != "account" || actor.DeviceUUID != registeredID {
			t.Error("middleware did not give the enrolled device its correct identity")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	recorder = httptest.NewRecorder()
	presence := signed("/presence", registeredID)
	handler.ServeHTTP(recorder, presence)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("full bootstrap replay capacity blocked the enrolled request: %d", recorder.Code)
	}
	replayed := g.VerifyBootstrap(presence, nil, registeredID, public)
	recorder = httptest.NewRecorder()
	if !Reply(recorder, replayed) || recorder.Code != http.StatusUnauthorized {
		t.Fatal("switching authentication modes allowed duplicate nonce use")
	}
}
