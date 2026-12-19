package relay

import (
	"crypto/rand"
	"net"
	"sync"
	"time"
)

// Only a ticket-authenticated info request can allocate a short-lived challenge.
// Confirm receipt over the original TLS connection. Never reply to a UDP source.
type probeChecks struct {
	mu      sync.Mutex
	pending map[[16]byte]chan struct{}
}

func (p *probeChecks) respond(conn net.Conn, info Message, done <-chan struct{}) {
	var nonce [16]byte
	rand.Read(nonce[:])
	received := make(chan struct{})
	p.mu.Lock()
	if len(p.pending) >= 32 {
		p.mu.Unlock()
		WriteMessage(conn, info)
		return
	}
	if p.pending == nil {
		p.pending = make(map[[16]byte]chan struct{})
	}
	p.pending[nonce] = received
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, nonce)
		p.mu.Unlock()
	}()
	info.Capabilities = append(info.Capabilities, "probeCheck1")
	info.ProbeNonce = nonce[:]
	if WriteMessage(conn, info) != nil {
		return
	}
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
	case <-received:
		WriteMessage(conn, Message{Op: "probeReceived", ProbeNonce: nonce[:]})
	}
}

const ProbeCheckPrefix = "QDH1"

func (p *probeChecks) accept(packet []byte) bool {
	if len(packet) != len(ProbeCheckPrefix)+16 || string(packet[:len(ProbeCheckPrefix)]) != ProbeCheckPrefix {
		return false
	}
	key := [16]byte(packet[len(ProbeCheckPrefix):])
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.pending[key]; c != nil {
		delete(p.pending, key)
		close(c)
	}
	return true
}
