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
