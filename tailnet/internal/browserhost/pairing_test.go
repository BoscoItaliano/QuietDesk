package browserhost

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"
)

func TestAuthenticOfferExpires(t *testing.T) {
	invite := invitation{
		Version: version, Origin: "https://controller.example", Signal: "https://signal.example",
		Route: "route", Ticket: "test secret", Expires: time.Now().Add(-time.Minute).Unix(),
	}
	const offer = "browser SDP"
	mac := hmac.New(sha256.New, []byte(invite.Ticket))
	fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%d\n%s", invite.Version, invite.Origin, invite.Signal, invite.Route,
		invite.Expires, digest([]byte(offer)))
	if invite.authenticates(offer, b64.EncodeToString(mac.Sum(nil))) {
		t.Fatal("expired invitation admitted an authentic offer")
	}
}
