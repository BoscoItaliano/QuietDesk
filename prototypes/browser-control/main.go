package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pion/dtls/v3"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

//go:embed page.html
var page []byte

var h264 = webrtc.RTPCodecCapability{
	MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
	SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
}

type fixture struct {
	mu                                         sync.Mutex
	peer                                       *webrtc.PeerConnection
	track                                      *webrtc.TrackLocalStaticSample
	channel                                    *webrtc.DataChannel
	ticket                                     string
	deadline                                   time.Time
	claimed, viewing, control, revoked, closed bool
	clicks                                     int
}

func (f *fixture) stop() {
	f.mu.Lock()
	f.closed, f.viewing, f.control = true, false, false
	f.ticket = ""
	f.mu.Unlock()
	_ = f.peer.Close()
}

func (f *fixture) receive(channel *webrtc.DataChannel, message webrtc.DataChannelMessage) {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	payload := string(message.Data)
	var response string
	end := false
	switch {
	case !message.IsString || len(payload) > 128:
		response, end = "invalid-message", true
	case strings.HasPrefix(payload, "ticket:"):
		switch {
		case f.viewing:
			response = "ticket-used"
		case time.Now().After(f.deadline) || subtle.ConstantTimeCompare([]byte(payload), []byte("ticket:"+f.ticket)) != 1:
			response, end = "ticket-rejected", true
		default:
			f.ticket, f.viewing = "", true
			response = "viewing"
		}
	case !f.viewing:
		response, end = "ticket-required", true
	case payload == clickAction:
		switch {
		case f.revoked:
			response = "control-revoked"
		case !f.control:
			response = "control-required"
		default:
			f.clicks++
			f.control = false
			response = "clicked"
		}
	case payload == "end":
		response, end = "ended", true
	default:
		response, end = "invalid-message", true
	}
	if end {
		f.closed, f.viewing, f.control = true, false, false
		f.ticket = ""
	}
	_ = channel.SendText(response)
	log.Printf("host %s clicks=%d", response, f.clicks)
	f.mu.Unlock()
	if end {
		// Give the reliable channel time to deliver the terminal status.
		time.AfterFunc(300*time.Millisecond, f.stop)
	}
}

func (f *fixture) operator(command string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || !f.viewing || f.channel == nil {
		return
	}
	switch command {
	case "permit":
		if !f.revoked && f.clicks == 0 {
			f.control = true
			_ = f.channel.SendText("control-permitted")
		}
	case "revoke":
		f.control, f.revoked = false, true
		_ = f.channel.SendText("revoked")
	}
}

func (f *fixture) signal(w http.ResponseWriter, r *http.Request, origin, fingerprint string, identityTest bool) {
	if r.Header.Get("Origin") != origin {
		http.Error(w, "fixture origin required", http.StatusForbidden)
		return
	}
	var offer webrtc.SessionDescription
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&offer); err != nil ||
		offer.Type != webrtc.SDPTypeOffer {
		http.Error(w, "offer required", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	if f.claimed || f.closed {
		f.mu.Unlock()
		http.Error(w, "offer already consumed", http.StatusGone)
		return
	}
	f.claimed = true
	f.mu.Unlock()
	if err := f.answer(w, r.Context(), offer, fingerprint, identityTest); err != nil {
		log.Printf("host signaling failed: %v", err)
		http.Error(w, "signaling failed", http.StatusBadRequest)
		f.stop()
	}
}

func (f *fixture) answer(w http.ResponseWriter, ctx context.Context, offer webrtc.SessionDescription, fingerprint string, identityTest bool) error {
	if err := f.peer.SetRemoteDescription(offer); err != nil {
		return err
	}
	answer, err := f.peer.CreateAnswer(nil)
	if err != nil {
		return err
	}
	gather := webrtc.GatheringCompletePromise(f.peer)
	if err := f.peer.SetLocalDescription(answer); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-gather:
	}
	answer = *f.peer.LocalDescription()
	if identityTest {
		// Preserve the pinned SDP fingerprint while the peer presents its replacement certificate.
		start, _, found := strings.Cut(answer.SDP, "a=fingerprint:sha-256 ")
		if !found {
			return errors.New("missing SHA-256 fingerprint")
		}
		line := strings.SplitN(answer.SDP[len(start):], "\r\n", 2)[0]
		answer.SDP = strings.ReplaceAll(answer.SDP, line, "a=fingerprint:sha-256 "+strings.ToUpper(fingerprint))
	}
	writeJSON(w, answer)
	return nil
}

func serveHost(turnAddress, password, source, mode string) error {
	frame, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	pinned, err := generateCertificate()
	if err != nil {
		return err
	}
	fingerprints, err := pinned.GetFingerprints()
	if err != nil {
		return err
	}
	fingerprint := fingerprints[0].Value
	cert := pinned
	if mode == "identity-sdp" || mode == "identity-dtls" {
		cert, err = generateCertificate()
		if err != nil {
			return err
		}
	}
	engine := &webrtc.MediaEngine{}
	if err := engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: h264, PayloadType: 102}, webrtc.RTPCodecTypeVideo); err != nil {
		return err
	}
	var settings webrtc.SettingEngine
	settings.SetDTLSCipherSuites(dtls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256)
	settings.SetSRTPProtectionProfiles(dtls.SRTP_AEAD_AES_128_GCM)
	peer, err := webrtc.NewAPI(webrtc.WithMediaEngine(engine), webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{
		Certificates:       []webrtc.Certificate{*cert},
		ICETransportPolicy: webrtc.ICETransportPolicyRelay,
		ICEServers:         []webrtc.ICEServer{{URLs: []string{"turn:" + turnAddress + "?transport=tcp"}, Username: turnUser, Credential: password}},
	})
	if err != nil {
		return err
	}
	f := &fixture{peer: peer, ticket: randomToken(), deadline: time.Now().Add(2 * time.Minute)}
	defer f.stop()
	f.track, err = webrtc.NewTrackLocalStaticSample(h264, "fixture", "quietdesk")
	if err != nil {
		return err
	}
	if _, err := peer.AddTrack(f.track); err != nil {
		return err
	}
	peer.OnDataChannel(func(channel *webrtc.DataChannel) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.closed || f.channel != nil || channel.Label() != "rwp59" {
			_ = channel.Close()
			return
		}
		f.channel = channel
		channel.OnMessage(func(message webrtc.DataChannelMessage) { f.receive(channel, message) })
		channel.OnClose(f.stop)
	})
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		log.Printf("host peer=%s", state)
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateDisconnected {
			f.stop()
		}
	})
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for now := range ticker.C {
			f.mu.Lock()
			if f.closed || now.After(f.deadline) {
				f.mu.Unlock()
				f.stop()
				return
			}
			if f.viewing {
				_ = f.track.WriteSample(media.Sample{Data: frame, Duration: 100 * time.Millisecond})
			}
			f.mu.Unlock()
		}
	}()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	router := http.NewServeMux()
	router.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		_, _ = w.Write(page)
	})
	router.HandleFunc("GET /controller.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(controller)
	})
	router.HandleFunc("GET /invite", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.closed || f.claimed {
			http.Error(w, "invite unavailable", http.StatusGone)
			return
		}
		invite := f.ticket
		if mode == "wrong-ticket" {
			invite = randomToken()
		}
		writeJSON(w, map[string]string{
			"fingerprint": fingerprint, "turnURL": "turn:" + turnAddress + "?transport=tcp",
			"turnUser": turnUser, "turnPassword": password, "ticket": invite,
		})
	})
	router.HandleFunc("POST /offer", func(w http.ResponseWriter, r *http.Request) {
		f.signal(w, r, origin, fingerprint, mode == "identity-dtls")
	})
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != listener.Addr().String() {
				http.Error(w, "fixture host required", http.StatusMisdirectedRequest)
				return
			}
			router.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 12 * time.Second,
	}
	go func() {
		scanCommands(f.operator)
		_ = server.Close()
	}()
	log.Printf("host %s", origin)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

//go:embed controller.js
var controller []byte

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(value)
}

func generateCertificate() (*webrtc.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return webrtc.GenerateCertificate(key)
}

func randomToken() string { return rand.Text() }

func scanCommands(handle func(string)) {
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		handle(input.Text())
	}
}

func main() {
	log.SetFlags(0)
	password := os.Getenv("RWP59_TURN_PASSWORD")
	if password == "" {
		log.Fatal("set RWP59_TURN_PASSWORD")
	}
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "relay":
		err = serveRelay(password)
	case len(os.Args) == 5 && os.Args[1] == "host":
		address, parseErr := net.ResolveTCPAddr("tcp4", os.Args[2])
		if parseErr != nil || !address.IP.Equal(net.IPv4(127, 0, 0, 1)) {
			log.Fatal("fixture requires a 127.0.0.1 TURN address")
		}
		err = serveHost(address.String(), password, os.Args[3], os.Args[4])
	default:
		err = fmt.Errorf("usage: fixture relay | fixture host TURN_ADDRESS H264_FILE MODE")
	}
	if err != nil {
		log.Fatal(err)
	}
}
