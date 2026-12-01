package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/testheadscale"
)

func TestSignedLineRoutesIssueKeyAndApplyEnrollmentLimit(t *testing.T) {
	f := newFixture(t, false)
	head := testheadscale.New()
	t.Cleanup(head.Close)
	_, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{Instance: lines.Instance{
		Name: "Fixture", ControlURL: head.URL, MaxAccounts: 8, MaxNodes: 8, Enabled: true},
		APIKey: testheadscale.APIKey}, false)
	if err != nil {
		t.Fatal(err)
	}
	account := f.create("lines-fixture")
	client := f.device()
	f.logIn(client, "lines-fixture")
	info := signed[wire.LinesResponse](t, client, http.MethodGet, "/lines", nil, http.StatusOK)
	if len(info.Lines) != 1 || !info.Lines[0].Available || info.Lines[0].Kind != lines.Platform {
		t.Fatal("signed caller did not receive public network candidate")
	}
	granted := signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, http.StatusOK)
	if granted.AuthKey == "" || granted.Mode != "authKey" {
		t.Fatal("signed enrollment returned no key")
	}
	for i := 0; i < 11; i++ {
		signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, http.StatusOK)
	}
	fail(t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, wire.CodeRateLimited)
	f.assertLogSafe(granted.AuthKey, testheadscale.APIKey)
	if _, err := f.db.ExecContext(t.Context(), "UPDATE accounts SET perms_json=? WHERE id=?",
		`{"platformNetwork":false}`, account.ID); err != nil {
		t.Fatal(err)
	}
	info = signed[wire.LinesResponse](t, client, http.MethodGet, "/lines", nil, http.StatusOK)
	if info.Lines[0].Available || info.Lines[0].Reason != "disabled" || info.Lines[0].ControlURL != "" {
		t.Fatal("disabled account received public network access")
	}
}

func TestSignedLineReadDistinguishesClientCancelFromServiceDeadline(t *testing.T) {
	f := newFixture(t, false)
	f.create("lines-cancel-fixture")
	device := f.device()
	f.logIn(device, "lines-cancel-fixture")

	for _, scenario := range []struct {
		name                 string
		cancelClient         bool
		beforeAuthentication bool
	}{
		{name: "cancel during authentication", cancelClient: true, beforeAuthentication: true},
		{name: "cancel before line lookup", cancelClient: true},
		{name: "server line lookup deadline"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			entered := make(chan struct{})
			canceled := func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(entered)
					<-r.Context().Done()
					next.ServeHTTP(w, r)
				})
			}

			var list http.Handler = http.HandlerFunc(f.service.listLines)
			switch {
			case scenario.beforeAuthentication:
				list = canceled(f.service.Guard.Device(list))
			case scenario.cancelClient:
				list = f.service.Guard.Device(canceled(list))
			default:
				list = f.service.Guard.Device(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					deadline, stop := context.WithDeadline(r.Context(), time.Now().Add(-time.Second))
					defer stop()
					f.service.listLines(w, r.WithContext(deadline))
				}))
			}

			const path = wire.APIPrefix + "/lines"
			mux := http.NewServeMux()
			mux.Handle("GET "+path, list)
			metrics := &httpx.RequestMetrics{}
			measured := httpx.MeasuredHandler(mux, httpx.ProxyPolicy{}, slog.New(slog.NewTextHandler(io.Discard, nil)), metrics)
			served := make(chan struct{})
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(served)
				measured.ServeHTTP(w, r)
			}))
			server.EnableHTTP2 = true
			server.StartTLS()
			t.Cleanup(server.Close)
			client := *device
			client.BaseURL, client.HTTP = server.URL, server.Client()

			limit, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			if scenario.cancelClient {
				ctx, cancel := context.WithCancel(limit)
				defer cancel()
				result := make(chan error, 1)
				go func() {
					response, err := client.Do(ctx, http.MethodGet, path, nil)
					if response != nil {
						_ = response.Body.Close()
					}
					result <- err
				}()
				select {
				case <-entered:
					cancel()
				case <-limit.Done():
					t.Fatal("signed HTTP/2 request did not reach the cancellation gate")
				}
				select {
				case err := <-result:
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("client received an HTTP response or a different error: %v", err)
					}
				case <-limit.Done():
					t.Fatal("client did not finish after cancellation")
				}
			} else {
				response, err := client.Do(limit, http.MethodGet, path, nil)
				if err != nil {
					t.Fatal(err)
				}
				failure := decodeResponse[wire.ErrorResponse](t, response, http.StatusServiceUnavailable)
				if response.ProtoMajor != 2 || failure.Error.Code != wire.CodeUnavailable {
					t.Fatalf("live HTTP/2 client received the wrong service error: %s", failure.Error.Code)
				}
			}
			select {
			case <-served:
			case <-limit.Done():
				t.Fatal("line handler did not finish")
			}

			counters := metrics.Counts()
			if scenario.cancelClient {
				if len(counters) != 0 {
					t.Fatalf("canceled request counted as an HTTP response: %+v", counters)
				}
			} else if len(counters) != 1 || counters[0].Status != http.StatusServiceUnavailable || counters[0].Total != 1 {
				t.Fatalf("live client service failure was not counted: %+v", counters)
			}
		})
	}
}
