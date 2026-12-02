package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"quietdesk/tailnet/internal/node"

	"tailscale.com/envknob"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func TestMobileDualNodesBridgeTCPAndUDPConcurrently(t *testing.T) {
	envknob.SetenvForTest(t, "TS_DISABLE_PORTMAPPER", "true")
	envknob.SetenvForTest(t, "TS_DEBUG_ALWAYS_USE_DERP", "true")

	startCoord := func() *testcontrol.Server {
		ctrl := &testcontrol.Server{
			RequireAuth: true,
			DERPMap:     integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"),
		}
		ctrl.HTTPTestServer = httptest.NewServer(ctrl)
		t.Cleanup(ctrl.HTTPTestServer.Close)
		return ctrl
	}

	coordA := startCoord()
	coordB := startCoord()

	enroll := func(ctrl *testcontrol.Server, name string) (uint64, string) {
		t.Helper()
		cfgBytes, _ := json.Marshal(StartConfig{
			StateDir:     t.TempDir(),
			ControlURL:   ctrl.HTTPTestServer.URL,
			Hostname:     name,
			AllowTestEnv: true,
		})
		var started StartResult
		if err := json.Unmarshal([]byte(StartJSON(string(cfgBytes))), &started); err != nil || !started.OK || started.Handle == 0 {
			t.Fatalf("StartJSON failed: %+v, %v", started, err)
		}
		t.Cleanup(func() { StopNode(started.Handle) })

		call := func(req node.Request) node.Response {
			rawReq, _ := json.Marshal(req)
			var res node.Response
			if err := json.Unmarshal([]byte(RequestJSON(started.Handle, string(rawReq))), &res); err != nil {
				t.Fatal(err)
			}
			return res
		}

		res := call(node.Request{ID: 1, Op: "login"})
		if res.Error != "" {
			t.Fatalf("login failed: %s", res.Error)
		}
		approved := false
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
			if !approved && res.AuthURL != "" {
				if !ctrl.CompleteAuth(res.AuthURL) {
					t.Fatal("test coordinator rejected login")
				}
				approved = true
			}
			if approved && res.State == "Running" && res.IP != "" {
				return started.Handle, res.IP
			}
			time.Sleep(50 * time.Millisecond)
			res = call(node.Request{ID: 2, Op: "status"})
		}
		t.Fatalf("node %s failed to reach Running: %+v", name, res)
		return 0, ""
	}

	// Host on coordB (simulating self-hosted Headscale) while viewer runs BOTH coordA and coordB simultaneously.
	viewerA, _ := enroll(coordA, "mobile-viewer-official")
	viewerB, _ := enroll(coordB, "mobile-viewer-headscale")
	hostB, hostIP := enroll(coordB, "desktop-host-headscale")

	tcp, udp, sharedPort, err := node.ListenLoopback()
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	defer udp.Close()

	go func() {
		conn, err := tcp.Accept()
		if err == nil {
			defer conn.Close()
			_, _ = io.Copy(conn, conn)
		}
	}()
	go func() {
		buf := make([]byte, 1500)
		for {
			n, src, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = udp.WriteTo(buf[:n], src)
		}
	}()

	shareReq, _ := json.Marshal(node.Request{ID: 10, Op: "share", Port: sharedPort, UDP: true})
	var shareRes node.Response
	_ = json.Unmarshal([]byte(RequestJSON(hostB, string(shareReq))), &shareRes)
	if shareRes.Error != "" {
		t.Fatalf("share failed: %s", shareRes.Error)
	}

	// Lookup on viewerA must report peerFound == false, while viewerB finds desktop-host-headscale!
	lookupReq, _ := json.Marshal(node.Request{ID: 11, Op: "lookup", Host: hostIP})
	var lookA, lookB node.Response
	_ = json.Unmarshal([]byte(RequestJSON(viewerA, string(lookupReq))), &lookA)
	if lookA.PeerFound {
		t.Fatalf("viewerA unexpectedly found coordB peer: %+v", lookA)
	}

	var openRes node.Response
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		_ = json.Unmarshal([]byte(RequestJSON(viewerB, string(lookupReq))), &lookB)
		if lookB.PeerFound {
			openReq, _ := json.Marshal(node.Request{ID: 12, Op: "open", Host: hostIP, Port: sharedPort})
			_ = json.Unmarshal([]byte(RequestJSON(viewerB, string(openReq))), &openRes)
			if openRes.Error == "" && openRes.Port > 0 {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if openRes.Port == 0 {
		t.Fatalf("viewerB failed to open bridge to %s:%d: %+v", hostIP, sharedPort, openRes)
	}

	// Verify peers listing includes desktop-host-headscale.
	peersReq, _ := json.Marshal(node.Request{ID: 13, Op: "peers"})
	var peersRes node.Response
	_ = json.Unmarshal([]byte(RequestJSON(viewerB, string(peersReq))), &peersRes)
	if len(peersRes.Peers) == 0 || peersRes.Peers[0].IP != hostIP {
		t.Fatalf("expected peer %s in peers list, got %+v", hostIP, peersRes.Peers)
	}

	// Round-trip both TCP and UDP over the 127.0.0.1 loopback bridge.
	dest := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(openRes.Port)))
	tcpConn, err := net.DialTimeout("tcp", dest, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer tcpConn.Close()
	_ = tcpConn.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := io.WriteString(tcpConn, "hello-mobile-tailnet"); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, len("hello-mobile-tailnet"))
	if _, err := io.ReadFull(tcpConn, reply); err != nil || string(reply) != "hello-mobile-tailnet" {
		t.Fatalf("TCP round-trip mismatch: %q, %v", reply, err)
	}

	udpConn, err := net.DialTimeout("udp", dest, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()
	_ = udpConn.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := io.WriteString(udpConn, "udp-mobile-frame"); err != nil {
		t.Fatal(err)
	}
	udpReply := make([]byte, len("udp-mobile-frame"))
	if _, err := io.ReadFull(udpConn, udpReply); err != nil || string(udpReply) != "udp-mobile-frame" {
		t.Fatalf("UDP round-trip mismatch: %q, %v", udpReply, err)
	}

	stopReq, _ := json.Marshal(node.Request{ID: 14, Op: "share", Port: 0})
	var stopped node.Response
	_ = json.Unmarshal([]byte(RequestJSON(hostB, string(stopReq))), &stopped)
	if stopped.Error != "" {
		t.Fatalf("unpublish failed: %+v", stopped)
	}
	_ = tcpConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := tcpConn.Read(reply); err != io.EOF {
		t.Fatalf("unpublish left established TCP tunnel open: %v", err)
	}

	statusReq, _ := json.Marshal(node.Request{ID: 15, Op: "status"})
	var status node.Response
	_ = json.Unmarshal([]byte(RequestJSON(hostB, string(statusReq))), &status)
	if status.IP != hostIP || status.Port != 0 || status.UDP {
		t.Fatalf("expected address without a published listener: %+v", status)
	}

	// The viewer's local bridge still accepts, but it must no longer connect to the host.
	closed, err := net.DialTimeout("tcp", dest, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer closed.Close()
	_ = closed.SetReadDeadline(time.Now().Add(7 * time.Second))
	if _, err := closed.Read(reply); err != io.EOF {
		t.Fatalf("unpublished TCP port stayed reachable: %v", err)
	}

}
