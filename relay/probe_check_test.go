package relay

import (
	"net"
	"testing"
	"time"
)

func TestProbeConfirmationIsSingleUseAndBoundToChallenge(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	var p probeChecks
	finished := make(chan struct{})
	go func() { defer close(finished); p.respond(server, Message{Op: "nodeInfo"}, t.Context().Done()) }()
	info, err := ReadMessage(client)
	if err != nil || len(info.ProbeNonce) != 16 {
		t.Fatalf("invalid challenge %v", err)
	}
	packet := append([]byte(ProbeCheckPrefix), info.ProbeNonce...)
	if p.accept(packet[:19]) {
		t.Fatal("accepted short request")
	}
	packet[4] ^= 1
	p.accept(packet)
	p.mu.Lock()
	size := len(p.pending)
	p.mu.Unlock()
	if size != 1 {
		t.Fatal("unrelated packet confirmed challenge")
	}
	packet[4] ^= 1
	p.accept(packet)
	p.accept(packet)
	if ack, err := ReadMessage(client); err != nil || ack.Op != "probeReceived" {
		t.Fatal("no TLS ack")
	}
	<-finished
	if len(p.pending) != 0 {
		t.Fatal("challenge leaked")
	}
}
