package httpx

import (
	"cmp"
	"slices"
	"sync"
)

type RequestCount struct {
	Route  string
	Status int
	Total  uint64
}

type RequestMetrics struct {
	mu     sync.Mutex
	counts map[requestKey]uint64
}

type requestKey struct {
	route  string
	status int
}

func (m *RequestMetrics) record(route string, status int) {
	if m == nil || route == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.counts == nil {
		m.counts = make(map[requestKey]uint64)
	}
	m.counts[requestKey{route, status}]++
}

func (m *RequestMetrics) Counts() []RequestCount {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	result := make([]RequestCount, 0, len(m.counts))
	for key, total := range m.counts {
		result = append(result, RequestCount{key.route, key.status, total})
	}
	m.mu.Unlock()
	slices.SortFunc(result, func(a, b RequestCount) int {
		if order := cmp.Compare(a.Route, b.Route); order != 0 {
			return order
		}
		return cmp.Compare(a.Status, b.Status)
	})
	return result
}
