package keys

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"

	"quietdesk/account/wire"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

type Kind string

const (
	Certificate Kind = "cert"
	Ticket      Kind = "ticket"
)

var kinds = [...]Kind{Certificate, Ticket}

type Ring struct {
	DB     *sql.DB
	Cipher *secret.Cipher
	Clock  clock.Clock
}

type Public struct {
	wire.SigningKey
	Kind      Kind   `json:"kind"`
	CreatedAt int64  `json:"createdAt"`
	RetiredAt *int64 `json:"retiredAt,omitempty"`
}

func (s Ring) Initialize(ctx context.Context) (string, error) {
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var id [16]byte
		rand.Read(id[:])
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('server_id', ?)
			ON CONFLICT (key) DO NOTHING`, hex.EncodeToString(id[:])); err != nil {
			return err
		}
		for _, kind := range kinds {
			_, private, err := s.active(ctx, tx, kind)
			clear(private)
			if errors.Is(err, sql.ErrNoRows) {
				_, err = s.insert(ctx, tx, kind, s.Clock.Now().Unix())
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return s.ServerID(ctx)
}

func (s Ring) ServerID(ctx context.Context) (string, error) {
	var id string
	if err := s.DB.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='server_id'`).Scan(&id); err != nil {
		return "", err
	}
	if !wire.ValidServerID(id) {
		return "", errors.New("invalid stored server ID")
	}
	return id, nil
}

func (s Ring) Ready(ctx context.Context) error {
	for _, kind := range kinds {
		_, private, err := s.active(ctx, s.DB, kind)
		if err != nil {
			return err
		}
		clear(private)
	}
	return nil
}

func (s Ring) Rotate(ctx context.Context, kind Kind) (string, error) {
	if kind != Certificate && kind != Ticket {
		return "", errors.New("signing key kind must be cert or ticket")
	}
	now := s.Clock.Now().Unix()
	var kid string
	err := store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		old, private, err := s.active(ctx, tx, kind)
		if err != nil {
			return err
		}
		clear(private)
		// Allow clients to discover the new public key before the old key retires.
		minimumOverlap := int64(300)
		_, err = tx.ExecContext(ctx, `UPDATE signing_keys SET retired_at=max(valid_through, ?) WHERE kid=?`, now+minimumOverlap, old)
		if err != nil {
			return err
		}
		kid, err = s.insert(ctx, tx, kind, now)
		return err
	})
	if err != nil {
		return "", err
	}
	return kid, nil
}

func (s Ring) List(ctx context.Context) ([]Public, error) {
	return readPublic(ctx, s.DB, 0, false)
}

func (s Ring) PublicKeys(ctx context.Context) (certs, tickets []wire.SigningKey, err error) {
	all, err := readPublic(ctx, s.DB, s.Clock.Now().Unix(), true)
	if err != nil {
		return nil, nil, err
	}
	certs, tickets = []wire.SigningKey{}, []wire.SigningKey{}
	for _, key := range all {
		switch key.Kind {
		case Certificate:
			certs = append(certs, key.SigningKey)
		case Ticket:
			tickets = append(tickets, key.SigningKey)
		}
	}
	return certs, tickets, nil
}

func readPublic(ctx context.Context, db store.DBTX, now int64, currentOnly bool) ([]Public, error) {
	rows, err := db.QueryContext(ctx, `SELECT kid, kind, public, created_at, retired_at FROM signing_keys
		WHERE NOT ? OR retired_at IS NULL OR retired_at >= ?
		ORDER BY kind, retired_at IS NOT NULL, created_at DESC, kid`, currentOnly, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []Public
	for rows.Next() {
		var record Public
		var key []byte
		if err := rows.Scan(&record.KID, &record.Kind, &key, &record.CreatedAt, &record.RetiredAt); err != nil {
			return nil, err
		}
		if len(key) != ed25519.PublicKeySize {
			return nil, errors.New("invalid stored public signing key")
		}
		record.Pub = wire.EncodeB64U(key)
		keys = append(keys, record)
	}
	return keys, rows.Err()
}

func (s Ring) SignCertificate(ctx context.Context, tx *sql.Tx, claims wire.Certificate) (string, error) {
	kid, private, err := s.active(ctx, tx, Certificate)
	if err != nil {
		return "", err
	}
	defer clear(private)
	claims.KID = kid
	token, err := wire.SignCertificate(claims, private)
	if err != nil {
		return "", err
	}
	return keepUntil(ctx, tx, kid, token, claims.ExpiresAt+int64(wire.CertificateClockTolerance.Seconds()))
}

func (s Ring) SignTicket(ctx context.Context, tx *sql.Tx, claims wire.RelayTicket) (string, error) {
	token, _, err := s.SignTicketWithKeyID(ctx, tx, claims)
	return token, err
}

func (s Ring) SignTicketWithKeyID(ctx context.Context, tx *sql.Tx, claims wire.RelayTicket) (string, string, error) {
	kid, private, err := s.active(ctx, tx, Ticket)
	if err != nil {
		return "", "", err
	}
	defer clear(private)
	claims.KID = kid
	token, err := wire.SignRelayTicket(claims, private)
	if err != nil {
		return "", "", err
	}
	token, err = keepUntil(ctx, tx, kid, token, claims.ExpiresAt)
	return token, kid, err
}

func keepUntil(ctx context.Context, tx *sql.Tx, kid, token string, expiry int64) (string, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE signing_keys SET valid_through=max(valid_through, ?) WHERE kid=?`, expiry, kid); err != nil {
		return "", err
	}
	return token, nil
}

func (s Ring) active(ctx context.Context, db store.DBTX, kind Kind) (string, ed25519.PrivateKey, error) {
	var kid string
	var public, encrypted []byte
	if err := db.QueryRowContext(ctx, `SELECT kid, public, private FROM signing_keys
		WHERE kind=? AND retired_at IS NULL`, kind).Scan(&kid, &public, &encrypted); err != nil {
		return "", nil, err
	}
	seed, err := s.Cipher.Open(encrypted, domain(kind, kid))
	if err != nil || len(seed) != ed25519.SeedSize {
		clear(seed)
		return "", nil, errors.New("cannot decrypt stored signing key")
	}
	defer clear(seed)
	private := ed25519.NewKeyFromSeed(seed)
	if subtle.ConstantTimeCompare(private.Public().(ed25519.PublicKey), public) != 1 {
		clear(private)
		return "", nil, errors.New("stored public signing key does not match")
	}
	return kid, private, nil
}

func (s Ring) insert(ctx context.Context, tx *sql.Tx, kind Kind, now int64) (string, error) {
	var entropy [6]byte
	rand.Read(entropy[:])
	kid := string(kind[0]) + hex.EncodeToString(entropy[:])
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return "", err
	}
	defer clear(private)
	seed := private.Seed()
	defer clear(seed)
	_, err = tx.ExecContext(ctx, `INSERT INTO signing_keys (kid, kind, public, private, created_at) VALUES (?, ?, ?, ?, ?)`,
		kid, kind, []byte(public), s.Cipher.Seal(seed, domain(kind, kid)), now)
	return kid, err
}

func domain(kind Kind, kid string) []byte {
	return []byte("QuietDesk server signing seed v1\n" + string(kind) + "/" + kid)
}
