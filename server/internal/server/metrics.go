package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"

	"quietdesk/server/internal/httpx"
)

func (s *Services) mountMetrics(mux *http.ServeMux) {
	options := s.options
	protect := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			local := !options.Proxy.Enabled && options.Proxy.SourceIP(r).IsLoopback()
			raw, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			requested := sha256.Sum256([]byte(raw))
			authorized := bearer && len(options.MetricsTokenDigest) == sha256.Size &&
				subtle.ConstantTimeCompare(requested[:], options.MetricsTokenDigest) == 1
			if !local && !authorized {
				http.Error(w, "访问受限", http.StatusForbidden)
				return
			}
			next(w, r)
		}
	}
	mux.HandleFunc("GET /metrics/client-incidents", protect(s.clientIncidentCounts))
	mux.HandleFunc("GET /metrics", protect(func(w http.ResponseWriter, r *http.Request) {
		if err := s.collectMetrics(w, r); err != nil {
			http.Error(w, "指标暂不可用", http.StatusServiceUnavailable)
		}
	}))
}

func (s *Services) collectMetrics(w http.ResponseWriter, r *http.Request) error {
	ctx, now := r.Context(), s.ring.Clock.Now()
	online, err := s.Presence.CountOnline(ctx)
	if err != nil {
		return err
	}
	instances, err := s.Lines.ListInstances(ctx)
	if err != nil {
		return err
	}
	relays, err := s.Relay.List(ctx)
	if err != nil {
		return err
	}
	grants, err := s.Lines.ActiveGrantCounts(ctx)
	if err != nil {
		return err
	}
	var sessions int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sessions WHERE state='active' AND expires_at>?", now.Unix()).Scan(&sessions); err != nil {
		return err
	}
	var totalGrants int
	for _, count := range grants {
		totalGrants += count
	}
	waiters := s.EventStream.Waiting()
	writes, duration := s.Lines.PolicyMetrics()
	records := s.options.RequestMetrics.Counts()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	metrics := prometheus{w}
	metrics.sample("qd_devices_online", "gauge", online)
	metrics.sample("qd_event_long_polls", "gauge", waiters)
	metrics.sample("qd_sessions_active", "gauge", sessions)
	metrics.sample("qd_headscale_grants_active", "gauge", totalGrants)
	metrics.sample("qd_headscale_policy_writes_total", "counter", writes)
	metrics.sample("qd_headscale_policy_write_seconds_total", "counter", duration.Seconds())
	metrics.kind("qd_http_requests_total", "counter")
	for _, entry := range records {
		metrics.request("qd_http_requests_total", entry)
	}
	metrics.kind("qd_http_errors_total", "counter")
	for _, entry := range records {
		if entry.Status >= 400 {
			metrics.request("qd_http_errors_total", entry)
		}
	}
	metrics.kind("qd_headscale_instance_healthy", "gauge")
	for _, instance := range instances {
		metrics.health("qd_headscale_instance_healthy", instance.ID, s.Lines.Healthy(instance))
	}
	metrics.kind("qd_relay_node_healthy", "gauge")
	for _, node := range relays {
		metrics.health("qd_relay_node_healthy", node.ID, node.State(now) == "ready")
	}
	return nil
}

type prometheus struct{ w http.ResponseWriter }

func (p prometheus) kind(name, kind string) { fmt.Fprintf(p.w, "# TYPE %s %s\n", name, kind) }

func (p prometheus) sample(name, kind string, value any) {
	p.kind(name, kind)
	fmt.Fprintf(p.w, "%s %v\n", name, value)
}

func (p prometheus) health(name, id string, healthy bool) {
	value := 0
	if healthy {
		value = 1
	}
	fmt.Fprintf(p.w, "%s{id=%q} %d\n", name, id, value)
}

func (p prometheus) request(name string, entry httpx.RequestCount) {
	fmt.Fprintf(p.w, "%s{route=%q,status=\"%d\"} %d\n", name, entry.Route, entry.Status, entry.Total)
}
