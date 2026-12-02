package browserhost

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"golang.org/x/time/rate"
)

func TestSignalingListenerRejectsOverflowAndRecovers(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	bounded := &limitedListener{Listener: listener, slots: make(chan struct{}, 1)}
	connect := func() net.Conn {
		client, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close() })
		return client
	}
	connect()
	first, err := bounded.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	next := make(chan net.Conn, 1)
	go func() {
		conn, _ := bounded.Accept()
		next <- conn
	}()
	overflow := connect()
	_ = overflow.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := overflow.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("overflow connection remained open: %v", err)
	}
	first.Close()
	connect()
	select {
	case conn := <-next:
		if conn == nil {
			t.Fatal("new connection rejected after slot released")
		}
		conn.Close()
	case <-time.After(time.Second):
		t.Fatal("released connection slot not reusable")
	}
}

func TestContinuousInputRequiresCurrentGrantAndIsBounded(t *testing.T) {
	var events []event
	var stopped bool
	s := session{
		budget:     *rate.NewLimiter(0, 4),
		emit:       func(e event) { events = append(events, e) },
		stop:       func() { stopped = true },
		viewing:    true,
		control:    "one-click",
		continuous: "current",
	}
	send := func(payload string) {
		s.receive(webrtc.DataChannelMessage{IsString: true, Data: []byte(payload)})
	}
	send(`{"type":"input","grant":"one-click","input":{"kind":"keyDown","keyCode":0}}`)
	send(`{"type":"input","grant":"previous","input":{"kind":"keyDown","keyCode":0}}`)
	send(`{"type":"input","grant":"current","input":{"kind":"keyDown","keyCode":0}}`)
	send(`{"type":"release","grant":"current"}`)
	if len(events) != 2 || events[0].Type != "input" || events[1].Type != "release" || stopped {
		t.Fatalf("unexpected input events: %v, stopped: %v", events, stopped)
	}
	send(`{"type":"input","grant":"current","input":{"kind":"keyDown","keyCode":0}}`)
	if !stopped || len(events) != 2 {
		t.Fatal("overflow reached the input sink")
	}
	stopped = false
	send(strings.Repeat(" ", 385))
	if !stopped {
		t.Fatal("oversized input did not close the session")
	}
}
