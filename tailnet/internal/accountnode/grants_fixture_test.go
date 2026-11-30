package accountnode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"quietdesk/account/kernel"
)

func TestHeadscaleGrantNodeFixture(t *testing.T) {
	if os.Getenv("QUIETDESK_RAW_GRANT_NODE") != "1" {
		t.Skip("started by the isolated Headscale grants check")
	}
	input, output := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	type ready struct{ IP, Failure string }
	failed := func(stage string) { _ = output.Encode(ready{Failure: stage}); t.Error(stage) }
	var config struct{ Origin, Key, Host string }
	if err := input.Decode(&config); err != nil {
		failed("read raw node setup")
		return
	}
	controller := New(t.Context(), t.TempDir(), true)
	defer controller.StopAll()
	const line = "platform"
	if err := controller.Ensure(kernel.LineConfig{ID: line, Kind: line, Hostname: config.Host, ControlURL: config.Origin}); err != nil {
		failed("start raw grant node: " + err.Error())
		return
	}
	if _, err := controller.Login(line, config.Key); err != nil {
		failed("enroll raw grant node")
		return
	}
	var ip string
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		status, err := controller.Status(line)
		if err == nil && status.State == "Running" && net.ParseIP(status.IP).To4() != nil {
			ip = status.IP
			break
		}
	}
	if ip == "" {
		failed("obtain IPv4 overlay address")
		return
	}
	node := controller.lines[line].helper.Server
	for _, address := range []string{":5908", ":5909"} {
		listener, err := node.Listen("tcp", address)
		if err != nil {
			failed("set up isolated echo listeners")
			return
		}
		defer listener.Close()
		go func() {
			for {
				connection, err := listener.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					_ = c.SetDeadline(time.Now().Add(time.Second))
					_, _ = io.CopyN(c, c, 1)
				}(connection)
			}
		}()
	}
	if err := output.Encode(ready{IP: ip}); err != nil {
		t.Fatal(err)
	}
	for {
		var request struct{ Dial string }
		if err := input.Decode(&request); errors.Is(err, io.EOF) {
			return
		} else if err != nil {
			t.Fatal("invalid test command")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 850*time.Millisecond)
		connection, err := node.Dial(ctx, "tcp", request.Dial)
		connected := false
		if err == nil {
			_ = connection.SetDeadline(time.Now().Add(850 * time.Millisecond))
			var echo [1]byte
			if _, err := connection.Write([]byte{42}); err == nil {
				_, err = io.ReadFull(connection, echo[:])
				connected = err == nil && echo[0] == 42
			}
			connection.Close()
		}
		cancel()
		if err := output.Encode(struct{ Connected bool }{connected}); err != nil {
			t.Fatal(err)
		}
	}
}
