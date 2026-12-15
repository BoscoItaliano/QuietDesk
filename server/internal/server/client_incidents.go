package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/ratelimit"
)

const maxDailyIncidentBuckets = 1024

func (s *Services) clientIncident(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor, _ := auth.DeviceActor(ctx)
	raw := auth.RequestBody(ctx)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var item wire.ClientIncident
	if len(raw) > 512 || dec.Decode(&item) != nil || dec.Decode(new(any)) != io.EOF || !item.Valid() {
		s.reply(w, 0, nil, badRequest())
		return
	}
	wait := s.Limiter.Allow(ratelimit.Key{Scope: "client-incidents", Value: actor.DeviceUUID}, config.Bucket{Count: 12, Seconds: 3600})
	if wait > 0 {
		s.reply(w, 0, nil, auth.Limited(wait))
		return
	}
	// Recheck membership and derive the platform from the registered device.
	// Updating known counters must keep working even when today's cap is full.
	day := s.ring.Clock.Now().Unix() / 86400
	result, err := s.db.ExecContext(ctx, `
    INSERT INTO client_incident_counts(day,platform,version,build,arch,role,stage,kind,reason,site,occurrences)
    SELECT ?1, d.platform, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, 1 FROM devices d
    WHERE d.uuid=?10 AND d.account_id=?11 AND d.status='active'
      AND d.platform IN ('windows','macos','linux','android','ios')
      AND ((SELECT count(*) FROM client_incident_counts WHERE day=?1)<?12 OR EXISTS (
          SELECT 1 FROM client_incident_counts WHERE day=?1 AND platform=d.platform AND version=?2
          AND build=?3 AND arch=?4 AND role=?5 AND stage=?6 AND kind=?7 AND reason=?8 AND site=?9))
    ON CONFLICT DO UPDATE SET occurrences=occurrences+1`,
		day, item.Version, item.Build, item.Arch, item.Role, item.Stage, item.Kind, item.Reason, item.Site,
		actor.DeviceUUID, actor.AccountID, maxDailyIncidentBuckets)
	if err != nil {
		s.reply(w, 0, nil, err)
		return
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		err = auth.Limited(3600)
	}
	s.reply(w, http.StatusOK, wire.OKResponse{OK: n == 1}, err)
}

type incidentCount struct {
	Day      string `json:"day"`
	Platform string `json:"platform"`
	wire.ClientIncident
	Count int64 `json:"count"`
}

// An authenticated, bounded breakdown keeps source hashes and version strings
// out of the unbounded historical series of a Prometheus server.
func (s *Services) clientIncidentCounts(w http.ResponseWriter, r *http.Request) {
	now := s.ring.Clock.Now().Unix() / 86400
	rows, err := s.db.QueryContext(r.Context(), `
        SELECT day,platform,version,build,arch,role,stage,kind,reason,site,occurrences
        FROM client_incident_counts WHERE day>? AND day<=?
        ORDER BY day DESC,occurrences DESC,platform,kind,stage,version,build,role,arch,reason,site`, now-14, now)
	if err != nil {
		http.Error(w, "故障统计暂不可用", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	result := []incidentCount{}
	for rows.Next() {
		var day int64
		var e incidentCount
		if err := rows.Scan(&day, &e.Platform, &e.Version, &e.Build, &e.Arch, &e.Role, &e.Stage, &e.Kind, &e.Reason, &e.Site, &e.Count); err != nil ||
			!e.Valid() || !wire.ValidPlatform(e.Platform) {
			http.Error(w, "故障统计暂不可用", http.StatusServiceUnavailable)
			return
		}
		e.Day = time.Unix(day*86400, 0).UTC().Format(time.DateOnly)
		result = append(result, e)
	}
	if rows.Err() != nil {
		http.Error(w, "故障统计暂不可用", http.StatusServiceUnavailable)
		return
	}
	httpx.JSON(w, http.StatusOK, result)
}
