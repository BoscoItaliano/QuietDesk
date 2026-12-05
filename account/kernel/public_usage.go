package kernel

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"time"

	"quietdesk/account/wire"
)

type publicDirectCounter interface {
	PublicDirectCounter(context.Context, string) (int64, error)
}

type publicDERPCounter interface {
	PublicDERPCounter(context.Context, string) (boot, origin string, total int64, err error)
}

// The cursor survives acknowledgment so each sample can subtract bytes already assigned to a prior UTC day.
type derpCursor struct {
	Boot                 string
	Total, Day, DayBytes int64
	// Direct counters are absent in state written before direct egress was reported.
	DirectTotal, DirectDayBytes int64 `json:",omitempty"`
}

type derpReport struct {
	Line string
	wire.PublicDERPUsageRequest
}

type publicUsage struct {
	Cursors map[string]derpCursor
	Pending []derpReport
}

// observe records the cumulative DERP and direct egress of one boot. A direct value below the
// last one, including -1 for a controller that cannot read it, leaves the direct counter unchanged.
func (u *publicUsage) observe(line, boot, origin string, total, direct, day int64) bool {
	last, exists := u.Cursors[line]
	newBoot := !exists || last.Boot != boot
	if newBoot {
		last = derpCursor{Boot: boot}
	}
	direct = max(direct, last.DirectTotal)
	if total < last.Total || !newBoot && day <= last.Day && total == last.Total && direct == last.DirectTotal {
		return false
	}
	if day > last.Day {
		last.Day, last.DayBytes, last.DirectDayBytes = day, 0, 0
	}
	last.DayBytes += total - last.Total
	last.Total = total
	last.DirectDayBytes += direct - last.DirectTotal
	last.DirectTotal = direct
	u.Cursors[line] = last
	report := derpReport{Line: line, PublicDERPUsageRequest: wire.PublicDERPUsageRequest{
		Boot: boot, ControlURL: origin, Day: last.Day, Bytes: last.DayBytes, Direct: last.DirectDayBytes,
	}}
	for i, r := range u.Pending {
		if r.Line == line && r.Boot == boot && r.Day == last.Day {
			u.Pending[i] = report
			return true
		}
	}
	u.Pending = append(u.Pending, report)
	return true
}

// The local counter belongs to the running tsnet instance. Read it outside the kernel and node routing locks.
func (k *Kernel) samplePublicUsage(ctx context.Context, lineID string) {
	k.usageSamples.Lock()
	defer k.usageSamples.Unlock()
	k.mu.Lock()
	active, err := k.lineSessionLocked()
	if err != nil || !k.state.Info.Features.PublicDERPUsage || k.nodes == nil {
		k.mu.Unlock()
		return
	}
	reader, ok := k.nodes.controller.(publicDERPCounter)
	var lines []wire.Line
	if ok {
		for _, line := range k.lineRoutes {
			if line.Kind == "platform" && (lineID == "" || line.ID == lineID) &&
				slices.ContainsFunc(k.linePresence, func(p wire.PresenceLine) bool { return p.Line == line.ID }) {
				lines = append(lines, line)
			}
		}
	}
	k.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	type sample struct {
		line, boot, origin string
		total, direct      int64
	}
	var samples []sample
	for _, line := range lines {
		boot, origin, total, err := reader.PublicDERPCounter(ctx, line.ID)
		if err == nil && origin == line.ControlURL && total >= 0 {
			direct := int64(-1)
			if reader, ok := reader.(publicDirectCounter); ok {
				if n, err := reader.PublicDirectCounter(ctx, line.ID); err == nil {
					direct = n
				}
			}
			samples = append(samples, sample{line.ID, boot, origin, total, direct})
		}
		if ctx.Err() != nil {
			break
		}
	}
	if len(samples) == 0 {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.sessionCurrentLocked(active) || k.loggingOut {
		return
	}
	usage := publicUsage{Cursors: make(map[string]derpCursor)}
	if old := k.state.PublicUsage; old != nil {
		maps.Copy(usage.Cursors, old.Cursors)
		usage.Pending = slices.Clone(old.Pending)
	}
	day := active.client.now().Unix() / 86400
	changed := false
	for _, s := range samples {
		if usage.observe(s.line, s.boot, s.origin, s.total, s.direct, day) {
			changed = true
		}
	}
	if changed {
		next := k.state
		next.PublicUsage = &usage
		_ = k.storeLocked(next)
	}
}

func (k *Kernel) sendPublicUsage(ctx context.Context, active session) {
	k.mu.Lock()
	if !k.sessionCurrentLocked(active) || !k.state.Info.Features.PublicDERPUsage || k.state.PublicUsage == nil {
		k.mu.Unlock()
		return
	}
	pending := slices.Clone(k.state.PublicUsage.Pending)
	k.mu.Unlock()
	day := active.client.now().Unix() / 86400
	delivered := make(map[derpReport]bool)
	for _, report := range pending {
		if report.Day <= day-wire.PublicDERPUsageDays {
			delivered[report] = true
			continue
		}
		if report.Day > day {
			continue
		}
		var reply wire.OKResponse
		err := k.deviceRequest(ctx, active, http.MethodPost, "/lines/"+report.Line+"/usage", report.PublicDERPUsageRequest, &reply)
		if err == nil && reply.OK {
			delivered[report] = true
		}
		if ctx.Err() != nil || active.ctx.Err() != nil || err != nil && (serviceCode(err) == "" || serviceCode(err) == wire.CodeUnavailable) {
			break
		}
	}
	if len(delivered) == 0 {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.sessionCurrentLocked(active) || k.state.PublicUsage == nil {
		return
	}
	usage := *k.state.PublicUsage
	usage.Pending = slices.DeleteFunc(slices.Clone(usage.Pending), func(r derpReport) bool { return delivered[r] })
	next := k.state
	next.PublicUsage = &usage
	_ = k.storeLocked(next)
}

func (k *Kernel) watchPublicUsage(active session) {
	for active.ctx.Err() == nil {
		k.samplePublicUsage(active.ctx, "")
		ctx, cancel := context.WithTimeout(active.ctx, 5*time.Second)
		k.sendPublicUsage(ctx, active)
		cancel()
		now := active.client.now().UTC()
		nextDay := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
		if !k.sleep(active.ctx, min(30*time.Second, nextDay.Sub(now))) {
			return
		}
	}
}
