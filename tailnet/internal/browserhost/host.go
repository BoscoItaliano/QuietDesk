package browserhost

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/dtls/v3"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"golang.org/x/time/rate"
	"quietdesk/account/wire"
)

const offerPath = "/offer/"
const maxSDP = 64 << 10

var opus = webrtc.RTPCodecCapability{
	MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2,
	SDPFmtpLine: "minptime=10;useinbandfec=1;stereo=1;sprop-stereo=1",
}

type browserAudioTrack struct {
	*webrtc.TrackLocalStaticSample
	bound atomic.Bool
}

func (track *browserAudioTrack) Bind(context webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	codec, err := track.TrackLocalStaticSample.Bind(context)
	track.bound.Store(err == nil)
	return codec, err
}

func (track *browserAudioTrack) Unbind(context webrtc.TrackLocalContext) error {
	track.bound.Store(false)
	return track.TrackLocalStaticSample.Unbind(context)
}

var h264 = webrtc.RTPCodecCapability{
	MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
	SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
}

type event struct {
	Features      []string            `json:"features,omitempty"`
	ReceiveFiles  bool                `json:"receiveFiles,omitempty"`
	Collaboration *collaboration      `json:"collaboration,omitempty"`
	Type          string              `json:"type"`
	Answer        *wire.BrowserAnswer `json:"answer,omitempty"`
	Pair          *invitation         `json:"pair,omitempty"`
	X             *float64            `json:"x,omitempty"`
	Y             *float64            `json:"y,omitempty"`
	Request       string              `json:"request,omitempty"`
	Grant         string              `json:"grant,omitempty"`
	Input         json.RawMessage     `json:"input,omitempty"`
}

type signalRequest = wire.BrowserOffer

type command struct {
	Collaboration *collaboration     `json:"collaboration"`
	Offer         *wire.BrowserOffer `json:"offer"`
	Type          string             `json:"type"`
	Frame         []byte             `json:"frame"`
	Request       string             `json:"request"`
	Grant         string             `json:"grant"`
}

type session struct {
	audio                *browserAudioTrack
	browserReceivesFiles bool
	features             map[string]string
	mu                   sync.Mutex
	emit                 func(event)
	stop                 context.CancelFunc
	track                *webrtc.TrackLocalStaticSample
	channel              *webrtc.DataChannel
	claimed              bool
	ready                bool
	viewing              bool
	control              string
	continuous           string
	requested            string
	budget               rate.Limiter
	ended                bool
}

func Run(dir string) error {
	reader := bufio.NewScanner(os.Stdin)
	reader.Buffer(make([]byte, 64<<10), 2<<20)
	if !reader.Scan() {
		return errors.New("missing browser host configuration")
	}
	var cfg config
	if err := json.Unmarshal(reader.Bytes(), &cfg); err != nil {
		return err
	}
	var listener *net.TCPListener
	if cfg.Target == "" {
		var err error
		listener, err = net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: cfg.Port})
		if err != nil {
			return err
		}
		defer listener.Close()
		if cfg.Signal == "" {
			cfg.Signal = "http://" + listener.Addr().String()
		}
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	identity, err := loadIdentity(dir)
	if err != nil {
		return err
	}
	public, err := x509.MarshalPKIXPublicKey(&identity.PublicKey)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(5 * time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	invite := invitation{
		Audio:  true,
		Target: cfg.Target, Version: version, Origin: cfg.Origin, Signal: cfg.Signal, Route: rand.Text(),
		Fingerprint: digest(public), Ticket: rand.Text(), Expires: deadline.Unix(),
	}
	encoder := json.NewEncoder(os.Stdout)
	var output sync.Mutex
	s := session{budget: *rate.NewLimiter(180, 60), stop: cancel, emit: func(e event) {
		output.Lock()
		defer output.Unlock()
		if err := encoder.Encode(e); err != nil {
			cancel()
		}
	}}
	peer, err := s.setup(cfg, deadline)
	if err != nil {
		return err
	}
	defer peer.Close()

	spki := b64.EncodeToString(public)
	if listener != nil {
		handler := http.NewServeMux()
		handler.HandleFunc(offerPath+invite.Route, func(w http.ResponseWriter, r *http.Request) {
			s.signal(ctx, w, r, peer, identity, spki, invite)
		})
		server := http.Server{
			Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
			WriteTimeout: 18 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096,
		}
		defer server.Close()
		go func() {
			_ = server.Serve(&limitedListener{Listener: listener, slots: make(chan struct{}, 8)})
			cancel()
		}()
	}
	s.emit(event{Type: "pair", Pair: &invite})
	go func() {
		defer cancel()
		for reader.Scan() && ctx.Err() == nil {
			var msg command
			if json.Unmarshal(reader.Bytes(), &msg) != nil {
				return
			}
			if msg.Type == "offer" && invite.Target != "" && msg.Offer != nil {
				answer, status := s.negotiate(ctx, peer, identity, spki, invite, *msg.Offer)
				if status != http.StatusOK {
					return
				}
				s.emit(event{Type: "answer", Answer: &answer})
				continue
			}
			s.local(msg)
		}
	}()
	<-ctx.Done()
	return nil
}

type limitedListener struct {
	net.Listener
	slots chan struct{}
}

type limitedConn struct {
	net.Conn
	release func()
	once    sync.Once
}

func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.slots <- struct{}{}:
			return &limitedConn{Conn: conn, release: func() { <-l.slots }}, nil
		default:
			_ = conn.Close()
		}
	}
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

func (s *session) signal(ctx context.Context, w http.ResponseWriter, r *http.Request, peer *webrtc.PeerConnection,
	identity *ecdsa.PrivateKey, spki string, invite invitation) {
	if r.Header.Get("Origin") != invite.Origin {
		http.Error(w, "origin rejected", http.StatusForbidden)
		return
	}
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Origin", invite.Origin)
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request signalRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSDP))
	if err != nil || json.Unmarshal(body, &request) != nil {
		http.Error(w, "offer rejected", http.StatusForbidden)
		return
	}
	answer, status := s.negotiate(ctx, peer, identity, spki, invite, request)
	if status != http.StatusOK {
		http.Error(w, http.StatusText(status), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

func (s *session) negotiate(ctx context.Context, peer *webrtc.PeerConnection, identity *ecdsa.PrivateKey,
	spki string, invite invitation, request wire.BrowserOffer) (wire.BrowserAnswer, int) {
	var reply wire.BrowserAnswer
	if !invite.authenticates(request.SDP, request.MAC) {
		return reply, http.StatusForbidden
	}
	s.mu.Lock()
	claimed := s.claimed
	s.claimed = true
	s.mu.Unlock()
	if claimed {
		return reply, http.StatusGone
	}
	answer, err := s.answerSDP(ctx, peer, request.SDP)
	if err != nil {
		s.stop()
		return reply, http.StatusBadRequest
	}
	reply.Statement, reply.Signature, err = signAnswer(identity, spki, invite, request.SDP, answer)
	if err != nil {
		s.stop()
		return reply, http.StatusInternalServerError
	}
	return reply, http.StatusOK
}

func (s *session) answerSDP(ctx context.Context, peer *webrtc.PeerConnection, offer string) (string, error) {
	if err := peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", err
	}
	for _, transceiver := range peer.GetTransceivers() {
		if transceiver.Kind() == webrtc.RTPCodecTypeAudio && transceiver.Direction() == webrtc.RTPTransceiverDirectionSendonly {
			track, err := webrtc.NewTrackLocalStaticSample(opus, "system-audio", "quietdesk-audio")
			if err != nil {
				return "", err
			}
			audio := &browserAudioTrack{TrackLocalStaticSample: track}
			sender, err := peer.AddTrack(audio)
			if err != nil {
				return "", err
			}
			s.mu.Lock()
			s.audio = audio
			s.mu.Unlock()
			go drainRTCP(sender)
			break
		}
	}
	answer, err := peer.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	complete := webrtc.GatheringCompletePromise(peer)
	if err := peer.SetLocalDescription(answer); err != nil {
		return "", err
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case <-complete:
		return peer.LocalDescription().SDP, nil
	case <-wait.Done():
		return "", wait.Err()
	}
}

func (s *session) setup(cfg config, deadline time.Time) (*webrtc.PeerConnection, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	cert, err := webrtc.NewCertificate(key, x509.Certificate{
		NotBefore: time.Now().Add(-time.Minute),
		NotAfter:  deadline,
		KeyUsage:  x509.KeyUsageDigitalSignature,
	})
	if err != nil {
		return nil, err
	}
	engine := &webrtc.MediaEngine{}
	if err := engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: h264, PayloadType: 102}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, err
	}
	if err := engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: opus, PayloadType: 111}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	var settings webrtc.SettingEngine
	settings.SetDTLSCipherSuites(dtls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256)
	settings.SetSRTPProtectionProfiles(dtls.SRTP_AEAD_AES_128_GCM)
	configuration := webrtc.Configuration{Certificates: []webrtc.Certificate{*cert}}
	if cfg.TURN != "" {
		configuration.ICETransportPolicy = webrtc.ICETransportPolicyRelay
		configuration.ICEServers = []webrtc.ICEServer{{URLs: []string{cfg.TURN}, Username: cfg.User, Credential: cfg.Pass}}
	}
	peer, err := webrtc.NewAPI(webrtc.WithMediaEngine(engine), webrtc.WithSettingEngine(settings)).NewPeerConnection(configuration)
	if err != nil {
		return nil, err
	}
	s.track, err = webrtc.NewTrackLocalStaticSample(h264, "display", "quietdesk")
	if err != nil {
		_ = peer.Close()
		return nil, err
	}
	sender, err := peer.AddTrack(s.track)
	if err != nil {
		_ = peer.Close()
		return nil, err
	}
	go drainRTCP(sender)
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateDisconnected || state == webrtc.PeerConnectionStateFailed {
			s.stop()
		}
	})
	peer.OnDataChannel(s.attach)
	return peer, nil
}

func drainRTCP(sender *webrtc.RTPSender) {
	for {
		if _, _, err := sender.ReadRTCP(); err != nil {
			return
		}
	}
}

func (s *session) attach(ch *webrtc.DataChannel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.channel != nil || ch.Label() != version {
		_ = ch.Close()
		return
	}
	s.channel = ch
	ch.OnClose(s.stop)
	ch.OnOpen(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.ready = true
		s.emit(event{Type: "connected"})
		_ = ch.SendText("waiting")
		_ = ch.SendText("continuous-available")
		_ = ch.SendText("collaboration-available")
	})
	ch.OnMessage(s.receive)
}

func (s *session) receive(message webrtc.DataChannelMessage) {
	if !message.IsString || len(message.Data) > 32<<10 {
		s.stop()
		return
	}
	var input struct {
		Collaboration *collaboration
		Type          string
		Grant         string
		Request       string
		X, Y          *float64
		Input         json.RawMessage
	}
	if err := json.Unmarshal(message.Data, &input); err != nil {
		s.stop()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	if !s.budget.Allow() {
		s.stop()
		return
	}
	if input.Type != "collaboration" && len(message.Data) > 384 {
		s.stop()
		return
	}
	switch input.Type {
	case "collaboration":
		if input.Collaboration != nil {
			s.receiveCollaboration(*input.Collaboration)
		}
	case "end":
		s.ended, s.viewing, s.control, s.continuous = true, false, "", ""
		_ = s.channel.SendText("ended")
		time.AfterFunc(250*time.Millisecond, s.stop)
	case "request-control":
		if s.viewing && s.requested == "" && input.Request != "" {
			s.requested, s.control = input.Request, ""
			s.emit(event{Type: "request-control", Request: s.requested})
		}
	case "view-only":
		if s.requested != "" && input.Request == s.requested {
			s.emit(event{Type: "view-only", Request: s.requested})
			s.clearControl()
		}
	case "input", "release":
		if s.continuous != "" && input.Grant == s.continuous {
			s.emit(event{Type: input.Type, Grant: s.continuous, Input: input.Input})
		}
	case "click":
		if s.control == "" || input.Grant != s.control {
			return
		}
		if input.X == nil || input.Y == nil || *input.X < 0 || *input.X > 1 || *input.Y < 0 || *input.Y > 1 {
			s.stop()
			return
		}
		s.emit(event{Type: "click", X: input.X, Y: input.Y, Grant: s.control})
		s.control = ""
		_ = s.channel.SendText("control-used")
	}
}

func (s *session) local(msg command) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	switch msg.Type {
	case "collaboration":
		if msg.Collaboration != nil {
			s.localCollaboration(*msg.Collaboration)
		}
	case "view":
		if s.ready && !s.viewing {
			s.viewing = true
			_ = s.channel.SendText("viewing")
		}
	case "control":
		if s.viewing && s.continuous == "" && s.requested == "" {
			s.control = msg.Grant
			_ = s.channel.SendText("control:" + s.control)
		}
	case "continuous":
		if s.viewing && s.requested != "" && msg.Request == s.requested && s.continuous == "" {
			s.continuous = msg.Grant
			_ = s.channel.SendText("continuous:" + s.continuous)
		}
	case "revoke":
		if s.requested != msg.Request {
			return
		}
		if msg.Request == "" {
			s.control = ""
			if s.viewing {
				_ = s.channel.SendText("control-used")
			}
		} else {
			s.clearControl()
		}
	case "audio":
		if s.viewing && s.audio != nil && s.audio.bound.Load() && msg.Grant != "" &&
			msg.Grant == s.features["audio"] && len(msg.Frame) > 0 && len(msg.Frame) <= 1275 {
			_ = s.audio.WriteSample(media.Sample{Data: msg.Frame, Duration: 20 * time.Millisecond})
		}
	case "frame":
		if s.viewing && len(msg.Frame) > 0 {
			_ = s.track.WriteSample(media.Sample{Data: msg.Frame, Duration: 100 * time.Millisecond})
		}
	}
}

func (s *session) clearControl() {
	s.control, s.continuous, s.requested = "", "", ""
	if s.viewing {
		_ = s.channel.SendText("viewing")
	}
}
