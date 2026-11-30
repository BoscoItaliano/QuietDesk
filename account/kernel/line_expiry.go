package kernel

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"quietdesk/account/wire"
)

const (
	lineExpiringNotice = "lineExpiring"
	lineExpiryWindow   = 7 * 24 * time.Hour
)

func (k *Kernel) syncLineExpiryNoticesLocked(lines []wire.Line, now time.Time) error {
	next := k.state
	previous := next.LineExpiryNotified
	notified := make(map[string]int64, len(previous))
	current, threshold := now.Unix(), now.Add(lineExpiryWindow).Unix()

	var added []Notice
	for _, line := range lines {
		if line.Enrollment != "shared_key" || line.CredentialExpiresAt == nil {
			continue
		}
		expiry := *line.CredentialExpiresAt
		if prior, ok := previous[line.ID]; ok && prior == expiry {
			notified[line.ID] = expiry
			continue
		}
		if expiry <= current || expiry > threshold {
			continue
		}
		notified[line.ID] = expiry
		added = append(added, Notice{
			ID:   fmt.Sprintf("%s-%s-%d", lineExpiringNotice, line.ID, expiry),
			Type: lineExpiringNotice,
			Text: fmt.Sprintf("个人线路「%s」的共享密钥即将到期", line.Name),
			At:   current,
			Line: line.ID,
		})
	}

	retained := slices.DeleteFunc(slices.Clone(next.Notices), func(notice Notice) bool {
		if notice.Type != lineExpiringNotice {
			return false
		}
		expiry, ok := previous[notice.Line]
		return !ok || expiry <= current || notified[notice.Line] != expiry
	})
	next.Notices = append(retained, added...)
	if excess := len(next.Notices) - 64; excess > 0 {
		next.Notices = next.Notices[excess:]
	}
	if maps.Equal(previous, notified) && slices.Equal(k.state.Notices, next.Notices) {
		return nil
	}
	next.LineExpiryNotified = notified
	return k.storeLocked(next)
}
