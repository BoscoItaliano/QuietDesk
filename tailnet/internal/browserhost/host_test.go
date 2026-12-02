package browserhost

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"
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
