package e2e

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/nodetest"
	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

const capacityLoginIPCount = 100000
const capacitySessionIPCount = 10000

type capacityProfile struct {
	Devices      int `json:"devices"`
	Accounts     int `json:"accounts"`
	RequestHz    int `json:"requests_per_second"`
	Seconds      int `json:"seconds"`
	LoginWorkers int `json:"login_workers"`
}

type capacityProcessState struct {
	RSSBytes   int64   `json:"rss_bytes"`
	PercentCPU float64 `json:"percent_cpu"`
}

type accountCapacitySample struct {
	ElapsedSeconds float64              `json:"elapsed_seconds"`
	Service        capacityServiceState `json:"service"`
	Process        capacityProcessState `json:"server_process"`
}

type capacityOutcome struct {
	Scheduled int               `json:"scheduled"`
	Attempts  int               `json:"kernel_attempts"`
	Expected  int               `json:"expected"`
	ErrorRate float64           `json:"unexpected_error_rate"`
	Failures  map[string]int    `json:"unexpected_failure_codes"`
	Issue     capacityLatencies `json:"session_application"`
	EndToEnd  capacityLatencies `json:"end_to_end"`
}

type capacityReport struct {
	Profile               capacityProfile            `json:"profile"`
	Revision              string                     `json:"source_revision,omitempty"`
	GoVersion             string                     `json:"go_version"`
	OS                    string                     `json:"os"`
	Architecture          string                     `json:"architecture"`
	LogicalCPUs           int                        `json:"logical_cpus"`
	GoMaxProcs            int                        `json:"go_max_procs"`
	LoginIPCount          int                        `json:"fixture_login_ip_count"`
	SessionIPCount        int                        `json:"fixture_session_ip_count"`
	TLS                   string                     `json:"tls"`
	SeedSeconds           float64                    `json:"provisioning_seconds"`
	LoginSeconds          float64                    `json:"login_seconds"`
	ReadySeconds          float64                    `json:"presence_and_directory_ready_seconds"`
	Start                 capacityServiceState       `json:"database_and_service_start"`
	BeforeSessions        capacityServiceState       `json:"before_sessions"`
	AfterSessions         capacityServiceState       `json:"after_sessions"`
	ScheduleSeconds       float64                    `json:"schedule_seconds"`
	DrainSeconds          float64                    `json:"drain_seconds"`
	DispatchDelay         capacityLatencies          `json:"dispatch_delay"`
	SessionCases          map[string]capacityOutcome `json:"cases"`
	SessionHTTPRequests   int                        `json:"session_http_requests"`
	Samples               []accountCapacitySample    `json:"steady_samples"`
	FailedSamples         int                        `json:"failed_steady_samples"`
	ExpectedSamples       int                        `json:"expected_steady_samples"`
	TerminalSettleSeconds float64                    `json:"terminal_settle_seconds"`
	MinPolls              int                        `json:"steady_min_long_polls"`
	MinOnline             int                        `json:"steady_min_online"`
	MaxPolls              int                        `json:"steady_max_long_polls"`
	PeakServerRSS         int64                      `json:"steady_peak_server_rss_bytes"`
	MeanServerCPU         float64                    `json:"steady_mean_server_percent_cpu"`
	PeakServerCPU         float64                    `json:"steady_peak_server_percent_cpu"`
	PeakDatabaseBytes     int64                      `json:"steady_peak_database_plus_wal_bytes"`
	Finished              bool                       `json:"finished"`
}

func capacityInteger(t *testing.T, choice string, fallback, min, max int) int {
	t.Helper()
	raw := os.Getenv(choice)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > max {
		t.Fatalf("%s must be between %d and %d", choice, min, max)
	}
	return value
}

func capacityConfig(t *testing.T) capacityProfile {
	t.Helper()
	profile := capacityProfile{
		Devices:      capacityInteger(t, "QUIETDESK_CAPACITY_DEVICES", 2000, 2, 2000),
		Accounts:     capacityInteger(t, "QUIETDESK_CAPACITY_ACCOUNTS", 400, 2, 400),
		RequestHz:    capacityInteger(t, "QUIETDESK_CAPACITY_HZ", 5, 1, 5),
		Seconds:      capacityInteger(t, "QUIETDESK_CAPACITY_SECONDS", 600, 1, 600),
		LoginWorkers: capacityInteger(t, "QUIETDESK_CAPACITY_LOGIN_WORKERS", 8, 1, 16),
	}
	if profile.Devices%profile.Accounts != 0 || profile.Devices/profile.Accounts > 10 {
		t.Fatal("capacity fixture requires an equal 1–10 devices per account")
	}
	if profile.RequestHz*profile.Seconds > 9*profile.Accounts {
		t.Fatal("the synthetic profile exceeds the bounded per-account session mix")
	}
	return profile
}

func capacityFanout(ctx context.Context, total, workers int, apply func(int) error) error {
	group, cancel := context.WithCancel(ctx)
	defer cancel()
	var index atomic.Int64
	var first error
	var once sync.Once
	var wait sync.WaitGroup
	for range min(workers, total) {
		wait.Go(func() {
			for group.Err() == nil {
				i := int(index.Add(1) - 1)
				if i >= total {
					return
				}
				if err := apply(i); err != nil {
					once.Do(func() {
						first = fmt.Errorf("fixture operation %d: %w", i, err)
						cancel()
					})
					return
				}
			}
		})
	}
	wait.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}

func capacityScratch(t *testing.T) string {
	t.Helper()
	base := os.Getenv("QUIETDESK_CAPACITY_SCRATCH")
	if base == "" {
		base = filepath.Join("..", "..", "work", "account-capacity")
	}
	base, err := filepath.Abs(base)
	if err == nil {
		err = os.MkdirAll(base, 0700)
	}
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(base, "fixture.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("synthetic fixture retained at %s", root)
			return
		}
		_ = os.RemoveAll(root)
	})
	return root
}

type capacityChild struct {
	process   *os.Process
	ready     capacityFixtureReady
	client    *http.Client
	transport *http.Transport
}

func startCapacityChild(t *testing.T, root string, profile capacityProfile) capacityChild {
	t.Helper()
	directory := filepath.Join(root, "service")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	log, err := os.OpenFile(filepath.Join(root, "child.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	ownerRead, ownerWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ownerRead.Close()
	t.Cleanup(func() { _ = ownerWrite.Close() })
	command := exec.Command(os.Args[0], "-test.run=^TestQuietDeskCapacityChild$", "-test.timeout=25m")
	command.Stdin = ownerRead
	command.Env = append(os.Environ(), capacityChildDir+"="+directory, "QUIETDESK_CAPACITY_CHILD_ACCOUNTS="+strconv.Itoa(profile.Accounts))
	command.Stdout, command.Stderr = log, log
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	t.Cleanup(func() {
		_ = ownerWrite.Close()
		_ = command.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = command.Process.Kill()
			<-done
		}
	})
	var ready capacityFixtureReady
	deadline := time.Now().Add(5 * time.Minute)
	for {
		raw, err := os.ReadFile(filepath.Join(directory, "ready.json"))
		if err == nil {
			if json.Unmarshal(raw, &ready) != nil {
				t.Fatal("invalid capacity subprocess readiness response")
			}
			break
		}
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case early := <-done:
			done <- early
			t.Fatalf("capacity subprocess exited before readiness: %v", early)
		case <-time.After(100 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("timed out provisioning synthetic accounts")
			}
		}
	}
	origin, err := url.Parse(ready.Origin)
	if err != nil || origin.Scheme != "https" || !wire.ValidServerURL(ready.Origin, false) {
		t.Fatal("capacity server origin is not permitted")
	}
	ip, err := netip.ParseAddr(origin.Hostname())
	if err != nil || !ip.IsLoopback() || !wire.ValidRelayNodeID(ready.Node) {
		t.Fatal("capacity server is not an isolated loopback fixture")
	}
	cert, err := x509.ParseCertificate(ready.CA)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	t.Cleanup(transport.CloseIdleConnections)
	return capacityChild{process: command.Process, ready: ready, transport: transport,
		client: &http.Client{Transport: transport, Timeout: 4 * time.Second}}
}

func (c capacityChild) state(ctx context.Context, routes bool) (capacityServiceState, error) {
	if routes {
		return c.stateWithQuery(ctx, "?routes=1")
	}
	return c.stateWithQuery(ctx, "")
}

func (c capacityChild) stateWithQuery(ctx context.Context, query string) (capacityServiceState, error) {
	var result capacityServiceState
	path := capacityStatePath + query
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.ready.Origin+path, nil)
	if err != nil {
		return result, err
	}
	response, err := c.client.Do(req)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return result, fmt.Errorf("capacity metrics HTTP %d", response.StatusCode)
	}
	return result, json.NewDecoder(response.Body).Decode(&result)
}

func (c capacityChild) processState(ctx context.Context) (capacityProcessState, error) {
	var state capacityProcessState
	data, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(c.process.Pid), "-o", "rss=,pcpu=").Output()
	if err != nil {
		return state, err
	}
	values := strings.Fields(string(data))
	if len(values) != 2 {
		return state, errors.New("unexpected process sample")
	}
	rss, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil {
		return state, err
	}
	cpu, err := strconv.ParseFloat(values[1], 64)
	if err != nil {
		return state, err
	}
	return capacityProcessState{RSSBytes: rss * 1024, PercentCPU: cpu}, nil
}

func capacityWait(ctx context.Context, interval time.Duration, ready func() (bool, error)) error {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		ok, err := ready()
		if err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func openCapacityDevice(root string, child capacityChild, index, perAccount int) (*kernel.Kernel, error) {
	var storage [32]byte
	if _, err := rand.Read(storage[:]); err != nil {
		return nil, err
	}
	defer clear(storage[:])
	caps := []string{"viewer", "qdax1"}
	if index%perAccount == 0 {
		caps = append(caps, "host")
	}
	return kernel.Open(kernel.Options{
		StateDir:   filepath.Join(root, "devices", strconv.Itoa(index)),
		StorageKey: storage[:], Foreground: true, DefaultServer: child.ready.Origin,
		Transport: child.transport, Nodes: nodetest.New("100.64.0.2"),
		LocalPrefixes: func() []netip.Prefix { return nil },
		Device: kernel.DeviceMetadata{Name: fmt.Sprintf("Synthetic device %d", index), Platform: "macos",
			Model: "Capacity fixture", AppVersion: "0.7.3", OSVersion: "14", Caps: caps},
	})
}

func capacityLogin(ctx context.Context, root string, child capacityChild, profile capacityProfile, devices []*kernel.Kernel) error {
	perAccount := profile.Devices / profile.Accounts
	return capacityFanout(ctx, profile.Devices, profile.LoginWorkers, func(i int) error {
		device, err := openCapacityDevice(root, child, i, perAccount)
		if err != nil {
			return err
		}
		devices[i] = device
		err = device.LoginPassword(kernel.PasswordLogin{Username: capacityUsername(i / perAccount), Password: password})
		if err != nil {
			return err
		}
		login, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		if err := capacityWait(login, 20*time.Millisecond, func() (bool, error) {
			now := device.Snapshot()
			if now.Login.Error != nil {
				return false, *now.Login.Error
			}
			return now.Phase == kernel.LoggedIn, nil
		}); err != nil {
			return err
		}
		if i%perAccount == 0 {
			if err := device.SetHost(kernel.HostStatus{Sharing: true, Port: 5908, UDP: true}); err != nil {
				return err
			}
			ticket, err := device.HostTicket(login)
			if err != nil {
				return err
			}
			return device.RelayHostStatus(ticket.Node, true)
		}
		return nil
	})
}

func capacityDirectoryReady(ctx context.Context, child capacityChild, profile capacityProfile, devices []*kernel.Kernel) (capacityServiceState, error) {
	var snapshot capacityServiceState
	perAccount := profile.Devices / profile.Accounts
	err := capacityWait(ctx, 250*time.Millisecond, func() (bool, error) {
		var err error
		snapshot, err = child.state(ctx, false)
		if err != nil || snapshot.Online != profile.Devices || snapshot.ReadyHosts != profile.Accounts {
			return false, err
		}
		for _, device := range devices {
			view := device.Snapshot()
			if !view.Server.Reachable || len(view.Devices) != perAccount {
				return false, nil
			}
		}
		return true, nil
	})
	return snapshot, err
}

func capacityUnusedNID(devices []*kernel.Kernel) int {
	used := make(map[int]bool, len(devices))
	for _, device := range devices {
		used[device.Snapshot().Device.NID] = true
	}
	for id := 100000000; ; id++ {
		if !used[id] {
			return id
		}
	}
}

type capacityAttempt struct {
	kind     string
	failure  string
	issue    int64
	total    int64
	dispatch int64
}

var capacityCases = [...]string{"successful", "unreachable", "verification_failed"}

func capacityAttemptRun(ctx context.Context, profile capacityProfile, devices []*kernel.Kernel, missing, index int, due time.Time) (result capacityAttempt) {
	start := time.Now()
	result.dispatch = start.Sub(due).Nanoseconds()
	result.kind = capacityCases[index%len(capacityCases)]
	defer func() { result.total = time.Since(start).Nanoseconds() }()
	perAccount := profile.Devices / profile.Accounts
	targetAccount := (index / len(capacityCases)) % profile.Accounts
	cycle := index / (profile.Accounts * len(capacityCases))
	viewerAccount := (targetAccount + 1 + cycle%(profile.Accounts-1)) % profile.Accounts
	viewerIndex := viewerAccount*perAccount + (index+1)%perAccount
	viewer, host := devices[viewerIndex], devices[targetAccount*perAccount]
	target := host.Snapshot().Device.NID
	if result.kind == "unreachable" {
		target = missing
	}
	attempt, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	plan, err := viewer.RoutesByNID(attempt, target, true)
	result.issue = time.Since(start).Nanoseconds()
	if result.kind == "unreachable" {
		if err == nil {
			result.failure = "unexpected_route_for_unreachable_target"
		} else if code := kernel.PublicError(err).Code; code != string(wire.CodeTargetUnavailable) {
			result.failure = code
		}
		return result
	}
	if err != nil {
		result.failure = kernel.PublicError(err).Code
		return result
	}
	code := host.Snapshot().IDConnect.Code
	incorrect := result.kind == "verification_failed"
	if incorrect {
		code = "synthetic-incorrect-code"
	}
	if err := capacityProve(attempt, viewer, host, plan, code, incorrect); err != nil {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		_ = viewer.EndIDSession(cleanup, plan.Session, wire.SessionFailed, 0)
		stop()
		var fault capacityExchangeFault
		if errors.As(err, &fault) {
			result.failure = string(fault)
		} else {
			result.failure = kernel.PublicError(err).Code
		}
	}
	return result
}

type capacityExchangeFault string

func (f capacityExchangeFault) Error() string { return string(f) }

func capacityProve(ctx context.Context, viewer, host *kernel.Kernel, plan kernel.RoutePlan, code string, incorrect bool) error {
	hostStart, err := host.HostStart()
	if err != nil {
		return err
	}
	defer host.CancelExchange(hostStart.Session)
	viewerStart, err := viewer.ViewerStartID(plan.Target.NID, code, plan.Session)
	if err != nil {
		return err
	}
	defer viewer.CancelExchange(viewerStart.Session)
	h1, err := host.HostStep(ctx, hostStart.Session, viewerStart.Send)
	if err != nil {
		return err
	}
	v2, err := viewer.ViewerStep(ctx, viewerStart.Session, h1.Send)
	if err != nil {
		return err
	}
	h2, err := host.HostStep(ctx, hostStart.Session, v2.Send)
	if err != nil {
		return err
	}
	if h2.Decision != nil {
		if h2.Decision.Session != plan.Session || h2.Decision.Scope != wire.ScopeDesktop {
			return capacityExchangeFault("unexpected_host_admission")
		}
		id, err := auth.NewUUID()
		if err != nil {
			return err
		}
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			return err
		}
		defer clear(key[:])
		h2, err = host.HostFinish(hostStart.Session, true, &kernel.ExchangeCredential{
			ID: id, Key: key[:], Scope: wire.ScopeDesktop, ExpiresAt: h2.Decision.ExpiresAt,
		})
		if err != nil {
			return err
		}
	}
	end, err := viewer.ViewerStep(ctx, viewerStart.Session, h2.Send)
	if err != nil {
		return err
	}
	if end.Result == nil {
		return capacityExchangeFault("missing_authenticated_host_result")
	}
	if incorrect {
		if end.Result.OK || string(end.Result.Reason) != "bad_secret" || h2.EndSession != plan.Session {
			return capacityExchangeFault("incorrect_secret_not_rejected")
		}
		return host.CompleteIDRejection(h2.EndSession)
	}
	if !end.Result.OK {
		return capacityExchangeFault("unexpected_host_rejection_" + string(end.Result.Reason))
	}
	for _, side := range []struct {
		role string
		peer *kernel.Kernel
	}{{"viewer", viewer}, {"host", host}} {
		if err := side.peer.BeginIDSession(ctx, plan.Session, side.role, "relay"); err != nil {
			return err
		}
	}
	return host.EndIDSession(ctx, plan.Session, wire.SessionOK, 0)
}

type capacityTelemetry struct {
	samples []accountCapacitySample
	failed  int
}

func capacityCollect(ctx context.Context, child capacityChild, start time.Time) capacityTelemetry {
	var telemetry capacityTelemetry
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		sampleCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		service, serviceErr := child.state(sampleCtx, false)
		process, processErr := child.processState(sampleCtx)
		stop()
		if serviceErr == nil && processErr == nil {
			telemetry.samples = append(telemetry.samples, accountCapacitySample{
				ElapsedSeconds: time.Since(start).Seconds(), Service: service, Process: process,
			})
		} else if ctx.Err() == nil {
			telemetry.failed++
		}
		select {
		case <-ctx.Done():
			return telemetry
		case <-tick.C:
		}
	}
	return telemetry
}

func (r *capacityReport) collectTelemetry(data capacityTelemetry) {
	r.Samples, r.FailedSamples = data.samples, data.failed
	if len(r.Samples) == 0 {
		return
	}
	r.MinOnline = r.Samples[0].Service.Online
	r.MinPolls = r.Samples[0].Service.LongPolls
	for _, item := range r.Samples {
		r.MinOnline = min(r.MinOnline, item.Service.Online)
		r.MinPolls = min(r.MinPolls, item.Service.LongPolls)
		r.MaxPolls = max(r.MaxPolls, item.Service.LongPolls)
		r.PeakServerRSS = max(r.PeakServerRSS, item.Process.RSSBytes)
		r.PeakServerCPU = max(r.PeakServerCPU, item.Process.PercentCPU)
		r.PeakDatabaseBytes = max(r.PeakDatabaseBytes, item.Service.DatabaseBytes+item.Service.WALBytes)
		r.MeanServerCPU += item.Process.PercentCPU
	}
	r.MeanServerCPU /= float64(len(r.Samples))
}

func (r *capacityReport) summarize(raw []capacityAttempt) int {
	r.SessionCases = make(map[string]capacityOutcome)
	var dispatch []int64
	unexpected := 0
	for _, kind := range capacityCases {
		var issue, endToEnd []int64
		outcome := capacityOutcome{Failures: make(map[string]int)}
		for _, item := range raw {
			if item.kind != kind {
				continue
			}
			outcome.Scheduled++
			if item.issue > 0 {
				outcome.Attempts++
				issue = append(issue, item.issue)
				endToEnd = append(endToEnd, item.total)
				dispatch = append(dispatch, item.dispatch)
			}
			if item.failure == "" {
				outcome.Expected++
			} else {
				outcome.Failures[item.failure]++
				unexpected++
			}
		}
		if outcome.Scheduled != 0 {
			outcome.ErrorRate = float64(outcome.Scheduled-outcome.Expected) / float64(outcome.Scheduled)
		}
		outcome.Issue, outcome.EndToEnd = capacityPercentiles(issue), capacityPercentiles(endToEnd)
		r.SessionCases[kind] = outcome
	}
	r.DispatchDelay = capacityPercentiles(dispatch)
	return unexpected
}

func capacityWorkload(ctx context.Context, child capacityChild, profile capacityProfile, devices []*kernel.Kernel, report *capacityReport) (int, error) {
	total := profile.RequestHz * profile.Seconds
	outcomes := make([]capacityAttempt, total)
	missing := capacityUnusedNID(devices)
	var inFlight sync.WaitGroup
	limit := make(chan struct{}, 80)
	interval := time.Second / time.Duration(profile.RequestHz)
	duration := time.Duration(profile.Seconds) * time.Second
	start := time.Now()

	probe, stop := context.WithCancel(ctx)
	samples := make(chan capacityTelemetry, 1)
	go func() { samples <- capacityCollect(probe, child, start) }()

	waitUntil := func(point time.Time) error {
		timer := time.NewTimer(time.Until(point))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}

	var scheduleErr error
	for i := range total {
		due := start.Add(time.Duration(i) * interval)
		if scheduleErr = waitUntil(due); scheduleErr != nil {
			break
		}
		select {
		case limit <- struct{}{}:
			inFlight.Go(func() {
				defer func() { <-limit }()
				outcomes[i] = capacityAttemptRun(ctx, profile, devices, missing, i, due)
			})
		default:
			outcomes[i] = capacityAttempt{kind: capacityCases[i%len(capacityCases)], failure: "scheduler_overloaded"}
		}
	}
	if scheduleErr == nil {
		scheduleErr = waitUntil(start.Add(duration))
	}
	report.ScheduleSeconds = time.Since(start).Seconds()
	stop()
	report.collectTelemetry(<-samples)
	drain := time.Now()
	inFlight.Wait()
	report.DrainSeconds = time.Since(drain).Seconds()
	return report.summarize(outcomes), scheduleErr
}

func capacitySaveReport(t *testing.T, filename string, report capacityReport) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Error(err)
		return
	}
	payload, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Error(err)
		return
	}
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		t.Error(err)
		return
	}
	_, err = file.Write(append(payload, '\n'))
	if err := errors.Join(err, file.Close()); err != nil {
		t.Error(err)
	}
}

func TestQuietDeskAccountCapacity(t *testing.T) {
	output := os.Getenv("QUIETDESK_CAPACITY_OUTPUT")
	if output == "" {
		t.Skip("set QUIETDESK_CAPACITY_OUTPUT to run the isolated account service workload")
	}
	if !filepath.IsAbs(output) {
		t.Fatal("QUIETDESK_CAPACITY_OUTPUT must be an absolute artifact path")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("capacity report must use a fresh writable artifact path")
	}
	profile := capacityConfig(t)
	report := capacityReport{Profile: profile, Revision: os.Getenv("QUIETDESK_CAPACITY_REVISION"),
		GoVersion: runtime.Version(), OS: runtime.GOOS, Architecture: runtime.GOARCH, LogicalCPUs: runtime.NumCPU(),
		GoMaxProcs:   runtime.GOMAXPROCS(0),
		LoginIPCount: capacityLoginIPCount, SessionIPCount: capacitySessionIPCount, TLS: "loopback HTTPS with fixture trust roots"}
	defer func() { capacitySaveReport(t, output, report) }()
	ctx, cancel := context.WithTimeout(t.Context(), 22*time.Minute)
	defer cancel()
	scratch := capacityScratch(t)
	seed := time.Now()
	child := startCapacityChild(t, scratch, profile)
	report.SeedSeconds = time.Since(seed).Seconds()
	var err error
	if report.Start, err = child.state(ctx, false); err != nil {
		t.Fatal(err)
	}
	devices := make([]*kernel.Kernel, profile.Devices)
	t.Cleanup(func() {
		_ = capacityFanout(context.Background(), len(devices), 16, func(i int) error {
			if devices[i] != nil {
				devices[i].Close()
			}
			return nil
		})
	})
	login := time.Now()
	t.Logf("synthetic accounts provisioned in %.2fs, starting %d signed kernel logins", report.SeedSeconds, profile.Devices)
	err = capacityLogin(ctx, scratch, child, profile, devices)
	report.LoginSeconds = time.Since(login).Seconds()
	if err != nil {
		t.Fatal(err)
	}
	ready, stop := context.WithTimeout(ctx, 3*time.Minute)
	wait := time.Now()
	report.BeforeSessions, err = capacityDirectoryReady(ready, child, profile, devices)
	report.ReadySeconds = time.Since(wait).Seconds()
	stop()
	if err != nil {
		t.Fatalf("online readiness: %v (online=%d readyHosts=%d)", err, report.BeforeSessions.Online, report.BeforeSessions.ReadyHosts)
	}
	t.Logf("all %d devices online with synchronized directories (%d ready hosts, %d pending long polls)", report.BeforeSessions.Online, report.BeforeSessions.ReadyHosts, report.BeforeSessions.LongPolls)
	unexpected, workErr := capacityWorkload(ctx, child, profile, devices, &report)
	// Host refusals are authenticated on the wire before the queued signed end report is sent.
	// Check terminal accounting separately, after the paced workload and its latency samples.
	settleStarted := time.Now()
	terminal, stopTerminal := context.WithTimeout(ctx, 10*time.Second)
	expectedOK := report.SessionCases["successful"].Expected
	expectedBad := report.SessionCases["verification_failed"].Expected
	accountingErr := capacityWait(terminal, 150*time.Millisecond, func() (bool, error) {
		state, err := child.stateWithQuery(terminal, "?accounting=1")
		return state.EndedOK >= expectedOK && state.EndedBadSecret >= expectedBad, err
	})
	stopTerminal()
	report.TerminalSettleSeconds = time.Since(settleStarted).Seconds()
	report.AfterSessions, err = child.state(ctx, true)
	report.ExpectedSamples = (profile.Seconds + 1) / 2
	linesHealthy := false
	for _, route := range report.AfterSessions.Routes {
		switch route.Route {
		case "POST " + wire.APIPrefix + "/sessions":
			report.SessionHTTPRequests = route.Requests
		case "GET " + wire.APIPrefix + "/lines":
			linesHealthy = route.Requests > route.CanceledBeforeResponse && route.HTTPFailures == 0
		}
	}
	report.Finished = errors.Join(err, workErr, accountingErr) == nil && unexpected == 0 && linesHealthy &&
		len(report.Samples)*100 >= report.ExpectedSamples*95 && report.MinOnline == profile.Devices && report.MaxPolls > 0 &&
		report.SessionHTTPRequests == profile.RequestHz*profile.Seconds &&
		report.AfterSessions.EndedOK == expectedOK && report.AfterSessions.EndedBadSecret == expectedBad
	t.Logf("schedule %.3fs, %d steady samples, min online %d, peak pending polls %d, unexpected outcomes %d",
		report.ScheduleSeconds, len(report.Samples), report.MinOnline, report.MaxPolls, unexpected)
	if combined := errors.Join(err, workErr, accountingErr); combined != nil {
		t.Fatal(combined)
	}
	if !report.Finished {
		t.Errorf("capacity cohort did not sustain the intended workload; see sanitized result at %s", output)
	}
}
