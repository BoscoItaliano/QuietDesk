//go:build darwin || linux

package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/store"
	"quietdesk/server/internal/testclient"
	"quietdesk/server/internal/testheadscale"
)

const capacityWorkers = 8

type capacityLatency struct {
	Requests  int            `json:"requests"`
	Errors    int            `json:"errors"`
	ErrorRate float64        `json:"errorRate"`
	Codes     map[string]int `json:"errorCodes,omitempty"`
	P50       float64        `json:"p50Ms"`
	P95       float64        `json:"p95Ms"`
	P99       float64        `json:"p99Ms"`
}

type capacitySample struct {
	elapsed time.Duration
	failure string
}

func summarizeCapacity(samples []capacitySample) capacityLatency {
	result := capacityLatency{Requests: len(samples)}
	values := make([]time.Duration, 0, len(samples))
	for _, sample := range samples {
		if sample.failure != "" {
			if result.Codes == nil {
				result.Codes = make(map[string]int)
			}
			result.Errors++
			result.Codes[sample.failure]++
		}
		values = append(values, sample.elapsed)
	}
	slices.Sort(values)
	if len(values) != 0 {
		result.ErrorRate = float64(result.Errors) / float64(result.Requests)
		at := func(p int) float64 { return milliseconds(values[(len(values)*p+99)/100-1]) }
		result.P50, result.P95, result.P99 = at(50), at(95), at(99)
	}
	return result
}

type capacityObserver struct {
	mu       sync.Mutex
	requests map[string][]capacitySample
}

func (o *capacityObserver) observe(method, path string, elapsed time.Duration, status int) {
	failure := ""
	if status < 200 || status >= 300 {
		failure = "http_" + strconv.Itoa(status)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	key := method + " " + path
	o.requests[key] = append(o.requests[key], capacitySample{elapsed: elapsed, failure: failure})
}

func (o *capacityObserver) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	clear(o.requests)
}

func (o *capacityObserver) summary() map[string]capacityLatency {
	o.mu.Lock()
	defer o.mu.Unlock()
	result := make(map[string]capacityLatency, len(o.requests))
	for route, samples := range o.requests {
		result[route] = summarizeCapacity(samples)
	}
	return result
}

type capacityStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *capacityStatusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *capacityStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func capacityManagementProxy(t *testing.T, origin string) (string, *capacityObserver) {
	t.Helper()
	upstream, err := url.Parse(origin)
	if err != nil || upstream.Scheme != "http" || upstream.Hostname() != "127.0.0.1" ||
		upstream.Port() == "" || upstream.User != nil || upstream.Path != "" || upstream.RawQuery != "" || upstream.Fragment != "" {
		t.Fatal("capacity benchmark requires an isolated numeric loopback Headscale origin")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	t.Cleanup(transport.CloseIdleConnections)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	proxy.Transport = transport
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		w.WriteHeader(http.StatusBadGateway)
	}
	observer := &capacityObserver{requests: make(map[string][]capacitySample)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		writer := &capacityStatusWriter{ResponseWriter: w, status: http.StatusOK}
		proxy.ServeHTTP(writer, r)
		// The key uses only registered management templates.
		switch r.URL.Path {
		case "/api/v1/policy", "/api/v1/user", "/api/v1/node", "/api/v1/preauthkey", "/version":
			observer.observe(r.Method, r.URL.Path, time.Since(start), writer.status)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, observer
}

type capacityProcess struct {
	CPUSeconds float64 `json:"cpuSeconds"`
	PeakRSS    int64   `json:"processLifetimePeakRSSBytes"`
}

func sampleCapacityProcess(t *testing.T) capacityProcess {
	t.Helper()
	var stats syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &stats); err != nil {
		t.Fatal("could not measure benchmark process usage")
	}
	cpu := float64(stats.Utime.Sec+stats.Stime.Sec) + float64(stats.Utime.Usec+stats.Stime.Usec)/1e6
	rss := int64(stats.Maxrss)
	if runtime.GOOS == "linux" {
		rss *= 1024
	}
	return capacityProcess{CPUSeconds: cpu, PeakRSS: rss}
}

type capacityDBSize struct {
	Main int64 `json:"mainBytes"`
	WAL  int64 `json:"walBytes"`
}

func capacityLineEvents(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM events WHERE type=?", wire.EventLinesChanged).Scan(&count); err != nil {
		t.Fatal("could not count aggregate line-change events")
	}
	return count
}

func capacityDB(t *testing.T, db *sql.DB) capacityDBSize {
	t.Helper()
	var index int
	var name, filename string
	if err := db.QueryRowContext(t.Context(), "PRAGMA database_list").Scan(&index, &name, &filename); err != nil || name != "main" || filename == "" {
		t.Fatal("could not identify the isolated account SQLite database")
	}
	size := func(path string) int64 {
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal("could not measure SQLite file size")
		}
		return info.Size()
	}
	return capacityDBSize{Main: size(filename), WAL: size(filename + "-wal")}
}

type capacityGrant struct {
	OfferMS      float64 `json:"offerHTTPMs"`
	FirstEchoMS  float64 `json:"requestToFirstEchoMs"`
	RevocationMS float64 `json:"endToRepeatableDenialMs"`
	RuleCount    int     `json:"activePolicyRules"`
}

type capacityUpstreamUsage struct {
	CPUSeconds float64 `json:"setupAndBenchmarkCPUSeconds"`
	StartRSS   int64   `json:"startRSSBytes"`
	EndRSS     int64   `json:"endRSSBytes"`
}

type headscaleCapacityReport struct {
	Scenario               string                     `json:"scenario"`
	Headscale              string                     `json:"headscale"`
	OS                     string                     `json:"os"`
	Arch                   string                     `json:"arch"`
	Go                     string                     `json:"go"`
	CPUs                   int                        `json:"cpus"`
	Accounts               int                        `json:"accounts"`
	Workers                int                        `json:"workers"`
	SetupMS                float64                    `json:"setupMs"`
	WindowMS               float64                    `json:"enrollmentWindowMs"`
	Enrollment             capacityLatency            `json:"signedPlatformEnrollment"`
	Management             map[string]capacityLatency `json:"headscaleManagementHTTP"`
	PolicyWrites           uint64                     `json:"policyWrites"`
	PolicyVerifiedMS       float64                    `json:"policyWriteAndReadbackTotalMs"`
	PolicyDocumentBytes    int                        `json:"basePolicyDocumentBytes"`
	PolicyRules            int                        `json:"basePolicyRules"`
	StoredAssignments      int                        `json:"storedAssignments"`
	LineChangedEvents      int                        `json:"linesChangedEventsDuringEnrollment"`
	UpstreamUsers          int                        `json:"upstreamUsers"`
	DBBefore               capacityDBSize             `json:"accountDBBefore"`
	DBAfter                capacityDBSize             `json:"accountDBAfter"`
	CombinedUsage          capacityProcess            `json:"accountAndBenchmarkProcessUsage"`
	MeanEnrollmentCPUCores float64                    `json:"meanEnrollmentCPUCores"`
	Grant                  *capacityGrant             `json:"realTemporaryGrant,omitempty"`
	UpstreamUsage          *capacityUpstreamUsage     `json:"headscaleFixtureProcessUsage,omitempty"`
	Method                 []string                   `json:"method"`
}

type capacityDevice struct {
	client *testclient.Client
	nid    int
	key    []byte
}

func sourceCapacityCount(t *testing.T, exact int) int {
	t.Helper()
	set := os.Getenv("QUIETDESK_HEADSCALE_CAPACITY_ACCOUNTS")
	if set == "" {
		return exact
	}
	amount, err := strconv.Atoi(set)
	if err != nil || amount < 2 || amount > exact {
		t.Fatal("invalid capacity smoke account count")
	}
	return amount
}

func newCapacityDevice(t *testing.T, f fixture, index int) capacityDevice {
	t.Helper()
	ctx := t.Context()
	account, err := f.service.Accounts.CreateAccount(ctx, accounts.NewAccount{
		Username: fmt.Sprintf("capacity-owner-%03d", index), Password: password,
	}, "user", "127.0.0.1")
	if err != nil {
		t.Fatal("could not provision a synthetic account")
	}
	client, err := testclient.New(f.url, f.http.Client(), nil)
	if err != nil {
		t.Fatal("could not provision a signed benchmark device")
	}
	registration, err := devices.Validate(client.Device)
	if err != nil {
		t.Fatal("invalid signed benchmark device")
	}
	var admitted wire.LoginResponse
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		var err error
		admitted, err = f.service.Devices.Register(ctx, tx, account, registration, "127.0.0.1")
		return err
	}); err != nil {
		t.Fatal("could not register a synthetic account device")
	}
	return capacityDevice{client: client, nid: admitted.Device.NID}
}

func timeCapacityEnrollment(ctx context.Context, device *capacityDevice, retainKey bool) capacitySample {
	start := time.Now()
	errCode := ""
	response, err := device.client.Do(ctx, http.MethodPost, wire.APIPrefix+"/lines/platform/enroll", wire.EmptyRequest{})
	if err != nil {
		errCode = "transport"
	} else {
		defer response.Body.Close()
		input := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
		if response.StatusCode != http.StatusOK {
			errCode = "http_" + strconv.Itoa(response.StatusCode)
			var failure wire.ErrorResponse
			if input.Decode(&failure) == nil && failure.Error.Code != "" && failure.Error.Code.HTTPStatus() == response.StatusCode {
				errCode = string(failure.Error.Code)
			}
		} else {
			var line wire.LineEnrollResponse
			if err := input.Decode(&line); err != nil || line.Mode != "authKey" || line.AuthKey == "" {
				errCode = "invalid_response"
			} else if retainKey {
				device.key = []byte(line.AuthKey)
			}
		}
	}
	return capacitySample{elapsed: time.Since(start), failure: errCode}
}

func milliseconds(value time.Duration) float64 { return float64(value) / float64(time.Millisecond) }

func runHeadscaleCapacity(t *testing.T, f fixture, scenario, origin, key string, count int) (
	headscaleCapacityReport, []capacityDevice,
) {
	t.Helper()
	ctx := t.Context()
	setup := time.Now()
	management, observer := capacityManagementProxy(t, origin)
	instance, err := f.service.Lines.UpsertInstance(ctx, lines.InstanceConfig{APIKey: key, Instance: lines.Instance{
		Name: "Disposable policy capacity", ControlURL: origin, ManagementURL: management, Enabled: true,
		MaxAccounts: count, MaxNodes: count + 4, GrantsEnabled: true, MaxActiveGrants: 1, Isolation: lines.Explicit,
	}}, false)
	if err != nil {
		t.Fatal("could not configure isolated Headscale capacity fixture")
	}
	endpoints := make([]capacityDevice, count)
	for i := range endpoints {
		endpoints[i] = newCapacityDevice(t, f, i)
	}
	setupMS := milliseconds(time.Since(setup))
	before := capacityDB(t, f.db)
	lineEventsBefore := capacityLineEvents(t, f.db)
	writes, writeTime := f.service.Lines.PolicyMetrics()
	observer.reset()
	processBefore := sampleCapacityProcess(t)
	start := time.Now()
	results := make([]capacitySample, count)
	var group sync.WaitGroup
	for worker := range min(capacityWorkers, count) {
		group.Go(func() {
			for i := worker; i < count; i += min(capacityWorkers, count) {
				results[i] = timeCapacityEnrollment(ctx, &endpoints[i], scenario == "real" && i >= count-2)
			}
		})
	}
	group.Wait()
	wall := time.Since(start)
	process := sampleCapacityProcess(t)
	process.CPUSeconds -= processBefore.CPUSeconds
	totalWrites, totalWriteTime := f.service.Lines.PolicyMetrics()
	managementSamples := observer.summary()
	after := capacityDB(t, f.db)
	lineEvents := capacityLineEvents(t, f.db) - lineEventsBefore
	upstream := headscale.New(origin, key)
	policy, err := upstream.Policy(ctx)
	if err != nil {
		t.Fatal("could not read the complete measured policy")
	}
	var document struct{ ACLs []json.RawMessage }
	if err := json.Unmarshal([]byte(policy.Text), &document); err != nil {
		t.Fatal("could not validate the policy document")
	}
	users, err := upstream.Users(ctx, "")
	if err != nil {
		t.Fatal("could not count Headscale users")
	}
	var assigned int
	if err := f.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM account_hs WHERE instance_id=?", instance.ID).Scan(&assigned); err != nil {
		t.Fatal("could not count published account assignments")
	}
	report := headscaleCapacityReport{Scenario: scenario, Headscale: "v0.29.8", OS: runtime.GOOS,
		Arch: runtime.GOARCH, Go: runtime.Version(), CPUs: runtime.NumCPU(), Accounts: count, Workers: min(capacityWorkers, count),
		SetupMS: setupMS, WindowMS: milliseconds(wall), Enrollment: summarizeCapacity(results),
		Management: managementSamples, PolicyWrites: totalWrites - writes,
		PolicyVerifiedMS: milliseconds(totalWriteTime - writeTime), PolicyDocumentBytes: len(policy.Text),
		PolicyRules: len(document.ACLs), StoredAssignments: assigned, LineChangedEvents: lineEvents, UpstreamUsers: len(users),
		DBBefore: before, DBAfter: after, CombinedUsage: process, MeanEnrollmentCPUCores: process.CPUSeconds / wall.Seconds(),
		Method: []string{
			"One provisioned synthetic signed device per account; account/device setup timed separately from enrollment.",
			"Bounded parallel signed HTTP enrollment through the production service; latency includes batching and caller response decoding.",
			"Management HTTP samples via loopback observer; policy write total includes production readback verification.",
			"CPU window covers the co-resident Go account service, test client and management observer; fake mode also includes the Headscale API double.",
			"Peak RSS is the Go process lifetime maximum; SQLite main and WAL file sizes exclude upstream Headscale storage.",
		},
	}
	return report, endpoints
}

func writeHeadscaleCapacity(t *testing.T, report headscaleCapacityReport) {
	t.Helper()
	path := os.Getenv("QUIETDESK_HEADSCALE_CAPACITY_OUTPUT")
	if !filepath.IsAbs(path) {
		t.Fatal("set an absolute QUIETDESK_HEADSCALE_CAPACITY_OUTPUT report path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil || os.WriteFile(path, append(data, '\n'), 0600) != nil {
		t.Fatal("could not save aggregate Headscale capacity evidence")
	}
	t.Logf("%s Headscale: %d accounts, %d rules, %d writes, enrollment p95 %.1f ms, errors %d, window %.1f ms",
		report.Scenario, report.Accounts, report.PolicyRules, report.PolicyWrites, report.Enrollment.P95,
		report.Enrollment.Errors, report.WindowMS)
}

func requireCompleteHeadscaleCapacity(t *testing.T, report headscaleCapacityReport) {
	t.Helper()
	if report.Enrollment.Errors != 0 || report.PolicyRules != report.Accounts ||
		report.UpstreamUsers != report.Accounts || report.StoredAssignments != report.Accounts || report.PolicyWrites == 0 {
		t.Fatal("capacity run did not deliver all enrollments and their complete verified ACL")
	}
	for _, sample := range report.Management {
		if sample.Errors != 0 {
			t.Fatal("capacity run observed upstream management errors")
		}
	}
}

func TestFakeHeadscalePolicyCapacity(t *testing.T) {
	if os.Getenv("QUIETDESK_HEADSCALE_CAPACITY_FAKE") != "1" {
		t.Skip("opt-in capacity benchmark")
	}
	fake := testheadscale.New()
	t.Cleanup(fake.Close)
	report, _ := runHeadscaleCapacity(t, runServer(t), "fake", fake.URL, testheadscale.APIKey, sourceCapacityCount(t, 400))
	report.Headscale += " API double"
	writeHeadscaleCapacity(t, report)
	requireCompleteHeadscaleCapacity(t, report)
}
