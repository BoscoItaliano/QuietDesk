package wire

const (
	BrowserHostPath     = "/browser/host"
	BrowserSignalPath   = "/browser/signal"
	BrowserSignalPrefix = APIPrefix + BrowserSignalPath

	BrowserOfferLimit  = 24 << 10
	BrowserAnswerLimit = 56 << 10
)

type BrowserOffer struct {
	SDP string `json:"sdp"`
	MAC string `json:"mac"`
}

type BrowserAnswer struct {
	Statement string `json:"statement"`
	Signature string `json:"signature"`
}

type BrowserHostRegistration struct {
	Origin      string `json:"origin"`
	Fingerprint string `json:"fingerprint"`
	Expires     int64  `json:"expires"`
}

type BrowserHostRequest struct {
	Route  string                   `json:"route"`
	Open   *BrowserHostRegistration `json:"open,omitempty"`
	Answer *BrowserAnswer           `json:"answer,omitempty"`
	Close  bool                     `json:"close,omitempty"`
}

type BrowserHostReply struct {
	Offer *BrowserOffer `json:"offer,omitempty"`
}
