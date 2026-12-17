package presence

import (
	"slices"

	"quietdesk/account/wire"
)

// Online is the subset of a presence report needed for a cross-account route.
type Online struct {
	Sharing       bool
	AccountDirect bool
	LAN           []string
	Port          uint16
	IDConnect     bool
	Relay         *wire.RelayPresence
	Lines         []wire.PresenceLine
}

type Lookup func(account, device string, epoch int64) (Online, bool)

// ForgetRelay withdraws only the retired registration. The device itself,
// its listener and other routes remain online. A reused node ID must wait
// for a fresh report before viewers can obtain a ticket.
func (s *Service) ForgetRelay(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, report := range s.observations {
		relay := report.state.Relay
		if relay == nil {
			continue
		}
		if relay.Node == id {
			report.state.Relay = nil
		} else if i := slices.Index(relay.Additional, id); i >= 0 {
			updated := *relay
			updated.Additional = slices.Delete(slices.Clone(relay.Additional), i, i+1)
			report.state.Relay = &updated
		} else {
			continue
		}
		s.observations[key] = report
	}
}

// WithOnline holds current presence stable while a caller commits a short database operation.
func (s *Service) WithOnline(operation func(Lookup) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.clock.Now()
	return operation(func(account, device string, epoch int64) (Online, bool) {
		report, ok := s.observations[member{account, device}]
		if !ok || report.epoch != epoch || !report.online(now) {
			return Online{}, false
		}
		state := report.state
		return Online{
			Sharing: state.Sharing, AccountDirect: state.AccountDirect, LAN: slices.Clone(state.LAN), Port: uint16(state.Port),
			IDConnect: state.IDConnect != nil && state.IDConnect.Accept,
			Relay:     state.Relay, Lines: slices.Clone(state.Lines),
		}, true
	})
}
