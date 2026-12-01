package e2e

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/presence"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/server"
	"quietdesk/server/internal/store"
)

const capacityChildDir = "QUIETDESK_CAPACITY_CHILD_DIR"
const capacityStatePath = "/_capacity/state"

type capacityFixtureReady struct {
	Origin string `json:"origin"`
	CA     []byte `json:"ca"`
	Node   string `json:"node"`
}

type capacityLatencies struct {
	P50 float64 `json:"p50_ms"`
	P95 float64 `json:"p95_ms"`
	P99 float64 `json:"p99_ms"`
	Max float64 `json:"max_ms"`
}

func capacityPercentiles(durations []int64) capacityLatencies {
	if len(durations) == 0 {
		return capacityLatencies{}
	}
	sorted := slices.Clone(durations)
	slices.Sort(sorted)
	pick := func(percent int) float64 {
		return float64(sorted[(len(sorted)*percent+99)/100-1]) / float64(time.Millisecond)
	}
	return capacityLatencies{P50: pick(50), P95: pick(95), P99: pick(99), Max: pick(100)}
}

type capacityRouteSummary struct {
	Route                  string            `json:"route"`
	Requests               int               `json:"requests"`
	CanceledBeforeResponse int               `json:"canceled_before_response"`
	HTTPFailures           int               `json:"http_failures"`
	HTTPErrorRate          float64           `json:"http_error_rate"`
	Status                 map[int]int       `json:"status_counts"`
	Latency                capacityLatencies `json:"latency"`
}

type capacityRoute struct {
	durations []int64
	status    map[int]int
	canceled  int
}

type capacityMeters struct {
	mu        sync.Mutex
	routes    map[string]*capacityRoute
	protocols map[string]int
}

func (m *capacityMeters) record(route, protocol string, status int, duration time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.protocols[protocol]++
	row := m.routes[route]
	if row == nil {
		row = &capacityRoute{status: make(map[int]int)}
		m.routes[route] = row
	}
	if status == 0 {
		row.canceled++
	} else {
		row.status[status]++
	}
	row.durations = append(row.durations, duration.Nanoseconds())
}

func (m *capacityMeters) snapshot() ([]capacityRouteSummary, map[string]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]capacityRouteSummary, 0, len(m.routes))
	for route, data := range m.routes {
		statuses := make(map[int]int, len(data.status))
		failures := 0
		for status, count := range data.status {
			statuses[status] = count
			if status >= 400 {
				failures += count
			}
		}
		count := len(data.durations)
		var errorRate float64
		if responses := count - data.canceled; responses != 0 {
			errorRate = float64(failures) / float64(responses)
		}
		result = append(result, capacityRouteSummary{
			Route: route, Requests: count, CanceledBeforeResponse: data.canceled, HTTPFailures: failures,
			HTTPErrorRate: errorRate, Status: statuses, Latency: capacityPercentiles(data.durations),
		})
	}
	slices.SortFunc(result, func(a, b capacityRouteSummary) int { return strings.Compare(a.Route, b.Route) })
	protocols := make(map[string]int, len(m.protocols))
	for protocol, requests := range m.protocols {
		protocols[protocol] = requests
	}
	return result, protocols
}

type capacityResponse struct {
	http.ResponseWriter
	ctx              context.Context
	status           int
	canceledAtHeader bool
}

func (w *capacityResponse) WriteHeader(status int) {
	w.status = status
	w.canceledAtHeader = w.ctx.Err() == context.Canceled
	w.ResponseWriter.WriteHeader(status)
}

func (w *capacityResponse) outcome() int {
	if w.canceledAtHeader || (w.status == 0 && w.ctx.Err() == context.Canceled) {
		return 0
	}
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *capacityResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type capacityServiceState struct {
	Online         int                    `json:"online"`
	ReadyHosts     int                    `json:"ready_hosts"`
	LongPolls      int                    `json:"long_polls"`
	DatabaseBytes  int64                  `json:"database_bytes"`
	WALBytes       int64                  `json:"wal_bytes"`
	Routes         []capacityRouteSummary `json:"routes,omitempty"`
	HTTPProtocols  map[string]int         `json:"http_protocols,omitempty"`
	EndedOK        int                    `json:"ended_ok,omitempty"`
	EndedBadSecret int                    `json:"ended_bad_secret,omitempty"`
}

type capacityHostIdentity struct {
	account, device string
	epoch           int64
}

func capacityReadyHosts(ctx context.Context, svc *server.Services, db *sql.DB) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT account_id,uuid,presence_epoch FROM devices
		WHERE status='active' AND instr(caps_json,'"host"')>0`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var hosts []capacityHostIdentity
	for rows.Next() {
		var host capacityHostIdentity
		if err := rows.Scan(&host.account, &host.device, &host.epoch); err != nil {
			return 0, err
		}
		hosts = append(hosts, host)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	ready := 0
	err = svc.Presence.WithOnline(func(lookup presence.Lookup) error {
		for _, identity := range hosts {
			host, ok := lookup(identity.account, identity.device, identity.epoch)
			if ok && host.Sharing && host.IDConnect && host.Relay != nil && host.Relay.Online {
				ready++
			}
		}
		return nil
	})
	return ready, err
}

func capacityFileSize(filename string) (int64, error) {
	entry, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return entry.Size(), nil
}

func capacityStateHandler(svc *server.Services, db *sql.DB, directory string, meters *capacityMeters) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		online, onlineErr := svc.Presence.CountOnline(ctx)
		hosts, hostErr := capacityReadyHosts(ctx, svc, db)
		dbBytes, dbErr := capacityFileSize(filepath.Join(directory, store.DatabaseName))
		walBytes, walErr := capacityFileSize(filepath.Join(directory, store.DatabaseName+"-wal"))
		if errors.Join(onlineErr, hostErr, dbErr, walErr) != nil {
			http.Error(w, "capacity state unavailable", http.StatusServiceUnavailable)
			return
		}
		state := capacityServiceState{Online: online, ReadyHosts: hosts, LongPolls: svc.EventStream.Waiting(),
			DatabaseBytes: dbBytes, WALBytes: walBytes}
		routes := r.URL.Query().Get("routes") == "1"
		if routes || r.URL.Query().Get("accounting") == "1" {
			err := db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE result='ok'),
				COUNT(*) FILTER (WHERE result='bad_secret') FROM sessions WHERE state='ended'`).
				Scan(&state.EndedOK, &state.EndedBadSecret)
			if err != nil {
				http.Error(w, "capacity session accounting unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		if routes {
			state.Routes, state.HTTPProtocols = meters.snapshot()
		}
		httpx.JSON(w, http.StatusOK, state)
	}
}

func capacityUsername(index int) string { return fmt.Sprintf("capacity-fixture-%04d", index) }

// This helper is invoked by the opt-in test in a separate process so the measured
// server's CPU and resident memory exclude the synthetic device processes.
func TestQuietDeskCapacityChild(t *testing.T) {
	directory := os.Getenv(capacityChildDir)
	if directory == "" {
		t.Skip("isolated capacity subprocess only")
	}
	count, err := strconv.Atoi(os.Getenv("QUIETDESK_CAPACITY_CHILD_ACCOUNTS"))
	if err != nil || count < 2 || count > 400 || !filepath.IsAbs(directory) {
		t.Fatal("invalid synthetic account fixture configuration")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatal("capacity subprocess requires a fresh empty directory")
	}
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		stop()
	}()
	db, err := store.Open(ctx, directory, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var master [32]byte
	if _, err := rand.Read(master[:]); err != nil {
		t.Fatal(err)
	}
	protected, err := secret.New(master)
	clear(master[:])
	if err != nil {
		t.Fatal(err)
	}
	ring := keys.Ring{DB: db, Cipher: protected, Clock: clock.Func(time.Now)}
	issuer, err := ring.Initialize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Update(ctx, db, func(settings *config.Settings) error {
		settings.Limits.LoginIP.Count = capacityLoginIPCount
		settings.Limits.SessionIP.Count = capacitySessionIPCount
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	test := httptest.NewUnstartedServer(nil)
	test.EnableHTTP2 = true
	test.Config.ReadHeaderTimeout = 10 * time.Second
	test.Config.ReadTimeout = 15 * time.Second
	test.Config.WriteTimeout = 45 * time.Second
	test.Config.IdleTimeout = 60 * time.Second
	defer test.Close()
	origin := "https://" + test.Listener.Addr().String()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	meters := &capacityMeters{routes: make(map[string]*capacityRoute), protocols: make(map[string]int)}
	f := fixture{http: test, db: db, url: origin, ring: ring, issuer: issuer}
	options := server.Options{ServerID: issuer, Name: "QuietDesk synthetic capacity", Version: "0.7.3",
		PublicURL: origin, Lifecycle: ctx,
		Mount: func(mux *http.ServeMux, svc *server.Services) {
			f.service = svc
			mux.HandleFunc("GET "+capacityStatePath, capacityStateHandler(svc, db, directory, meters))
		}}
	mux := server.Routes(db, ring, options, logger)
	actual := httpx.Handler(mux, options.Proxy, logger)
	test.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, route := mux.Handler(r)
		if !strings.HasPrefix(r.URL.Path, wire.APIPrefix+"/") || route == "" {
			actual.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		out := &capacityResponse{ResponseWriter: w, ctx: r.Context()}
		actual.ServeHTTP(out, r)
		meters.record(route, r.Proto, out.outcome(), time.Since(start))
	})
	test.StartTLS()
	_, _ = accountIDRelay(t, f) // The real relay probe enables the service's signed viewer-route issuance.
	if err := capacityFanout(ctx, count, 6, func(index int) error {
		username := capacityUsername(index)
		_, err := f.service.Accounts.CreateAccount(ctx, accounts.NewAccount{Username: username, Password: password}, "user", "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ready := capacityFixtureReady{Origin: origin, CA: test.Certificate().Raw, Node: "rfixtureid"}
	data, err := json.Marshal(ready)
	if err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(directory, "ready.tmp")
	if err := os.WriteFile(temporary, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temporary, filepath.Join(directory, "ready.json")); err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
}
