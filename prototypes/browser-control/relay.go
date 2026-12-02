package main

import (
	"bytes"
	"log"
	"net"
	"sync/atomic"

	"github.com/pion/turn/v5"
)

const (
	turnUser    = "fixture"
	turnRealm   = "rwp59"
	clickAction = "rwp59-fixture-click"
)

type relayAudit struct {
	dtlsApp atomic.Uint64
	rtp     atomic.Uint64
	marker  atomic.Bool
}

type auditedRelay struct {
	turn.RelayAddressGeneratorStatic
	audit relayAudit
}

type auditedConn struct {
	net.PacketConn
	audit *relayAudit
}

func (r *auditedRelay) AllocatePacketConn(config turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	conn, addr, err := r.RelayAddressGeneratorStatic.AllocatePacketConn(config)
	if err != nil {
		return nil, nil, err
	}
	return auditedConn{PacketConn: conn, audit: &r.audit}, addr, nil
}

func (c auditedConn) WriteTo(packet []byte, addr net.Addr) (int, error) {
	if len(packet) >= 13 && packet[0] == 23 && packet[1] == 0xfe {
		c.audit.dtlsApp.Add(1)
	}
	// A negotiated dynamic RTP payload type, excluding RTCP packet types.
	if len(packet) >= 12 && packet[0]>>6 == 2 && packet[1]&0x7f >= 96 {
		c.audit.rtp.Add(1)
	}
	if bytes.Contains(packet, []byte(clickAction)) {
		c.audit.marker.Store(true)
	}
	return c.PacketConn.WriteTo(packet, addr)
}

func serveRelay(password string) error {
	conn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer conn.Close()
	relay := &auditedRelay{RelayAddressGeneratorStatic: turn.RelayAddressGeneratorStatic{
		RelayAddress: net.IPv4(127, 0, 0, 1), Address: "127.0.0.1",
	}}
	server, err := turn.NewServer(turn.ServerConfig{
		Realm: turnRealm,
		AuthHandler: func(request *turn.RequestAttributes) (string, []byte, bool) {
			if request.Username == turnUser && request.Realm == turnRealm {
				return turnUser, turn.GenerateAuthKey(turnUser, turnRealm, password), true
			}
			return "", nil, false
		},
		ListenerConfigs: []turn.ListenerConfig{{
			Listener: conn, RelayAddressGenerator: relay,
			PermissionHandler: func(_ net.Addr, peer net.IP) bool { return peer.IsLoopback() },
		}},
	})
	if err != nil {
		return err
	}
	defer server.Close()
	log.Printf("turn %s", conn.Addr())
	scanCommands(func(command string) {
		if command == "inspect" {
			log.Printf("relay dtls_application=%d rtp_header=%d clear_click_marker=%t",
				relay.audit.dtlsApp.Load(), relay.audit.rtp.Load(), relay.audit.marker.Load())
		}
	})
	return nil
}
