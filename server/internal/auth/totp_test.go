package auth

import (
	"testing"
	"time"
)

func TestRFC6238SHA1ReducedToSixDigits(t *testing.T) {
	// RFC 6238 Appendix B publishes the zero-padded eight-digit value.
	key := []byte("12345678901234567890")
	now := time.Unix(59, 0)
	if got := TOTPAt(key, now); got != "287082" {
		t.Fatalf("reference test vector mismatch: %q", got)
	}
	step, ok := MatchTOTP(key, "287082", now.Add(30*time.Second), -1)
	if !ok || step != 1 {
		t.Fatal("valid code from the previous step was rejected")
	}
	if _, ok := MatchTOTP(key, "287082", now, step); ok {
		t.Fatal("accepted the same code after its step was consumed")
	}
}
