package auth

import (
	"crypto/rand"
	"net/http"
	"sync"

	"quietdesk/account/wire"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/httpx"
)

type challengeEntry struct {
	challenge wire.POWChallenge
	purpose   wire.POWPurpose
}

type Proofs struct {
	clock  clock.Clock
	mu     sync.Mutex
	active map[string]challengeEntry
	trimAt int64
}

func NewProofs(c clock.Clock) *Proofs {
	return &Proofs{clock: c, active: map[string]challengeEntry{}}
}

func ValidPurpose(purpose wire.POWPurpose) bool {
	switch purpose {
	case wire.POWRegister, wire.POWLogin, wire.POWForgot, wire.POWDeviceCode:
		return true
	default:
		return false
	}
}

func (p *Proofs) New(purpose wire.POWPurpose, bits int) (wire.POWChallenge, error) {
	now := p.clock.Now()
	id, err := RandomToken()
	if err != nil {
		return wire.POWChallenge{}, err
	}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return wire.POWChallenge{}, err
	}
	challenge := wire.POWChallenge{ID: id, Salt: wire.EncodeB64U(salt[:]), Bits: bits,
		ExpiresAt: now.Add(wire.POWLifetime).Unix()}
	p.mu.Lock()
	defer p.mu.Unlock()
	if unix := now.Unix(); unix >= p.trimAt {
		for key, entry := range p.active {
			if unix >= entry.challenge.ExpiresAt {
				delete(p.active, key)
			}
		}
		p.trimAt = unix + 30
	}
	if len(p.active) >= 65536 {
		return wire.POWChallenge{}, Reject(wire.CodeUnavailable, "服务暂不可用")
	}
	p.active[id] = challengeEntry{challenge, purpose}
	return challenge, nil
}

func (p *Proofs) Consume(purpose wire.POWPurpose, solution wire.POWSolution) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.active[solution.ID]
	if !ok || entry.purpose != purpose || !entry.challenge.Verify(solution, p.clock.Now()) {
		return false
	}
	delete(p.active, solution.ID)
	return true
}

func (p *Proofs) Required(purpose wire.POWPurpose, bits int) error {
	challenge, err := p.New(purpose, bits)
	if err != nil {
		return err
	}
	return Failure{wire.ErrorResponse{
		Error:     wire.APIError{Code: wire.CodePOWRequired, Message: "请完成安全验证后重试"},
		Challenge: &challenge,
	}}
}

func (p *Proofs) Handler(policy func(*http.Request, wire.POWPurpose) (int, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request wire.POWChallengeRequest
		if httpx.ReadJSON(r, &request) != nil || !ValidPurpose(request.Purpose) {
			httpx.Error(w, wire.CodeBadRequest, "验证请求无效")
			return
		}
		bits, err := policy(r, request.Purpose)
		var challenge wire.POWChallenge
		if err == nil {
			challenge, err = p.New(request.Purpose, bits)
		}
		if err != nil {
			if !Reply(w, err) {
				httpx.Error(w, wire.CodeUnavailable, "服务暂不可用")
			}
			return
		}
		httpx.JSON(w, http.StatusOK, challenge)
	}
}
