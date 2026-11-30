package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

var smtpDomain = []byte("QuietDesk server SMTP password v1")

type Stored struct {
	DB       *sql.DB
	Cipher   *secret.Cipher
	Fallback Sender
}

type StoredConfig struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	From        string `json:"from"`
	Username    string `json:"username"`
	Password    []byte `json:"password,omitempty"`
	ImplicitTLS bool   `json:"implicitTLS"`
}

func readStored(ctx context.Context, database store.DBTX) (StoredConfig, bool, error) {
	var encoded string
	err := database.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key='smtp'`).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredConfig{}, false, nil
	}
	var config StoredConfig
	if err == nil {
		err = json.Unmarshal([]byte(encoded), &config)
	}
	return config, err == nil, err
}

func (s *Stored) Describe(ctx context.Context) (StoredConfig, bool, error) {
	cfg, ok, err := readStored(ctx, s.DB)
	cfg.Password = nil
	return cfg, ok, err
}

func (s *Stored) sender(ctx context.Context, db store.DBTX) (Sender, error) {
	cfg, ok, err := readStored(ctx, db)
	if err != nil {
		return nil, err
	}
	if !ok {
		return s.Fallback, nil
	}
	var password []byte
	if len(cfg.Password) != 0 {
		password, err = s.Cipher.Open(cfg.Password, smtpDomain)
		if err != nil {
			return nil, err
		}
		defer clear(password)
	}
	return &SMTP{Host: cfg.Host, Port: cfg.Port, From: cfg.From, Username: cfg.Username,
		Password: string(password), ImplicitTLS: cfg.ImplicitTLS}, nil
}

func (s *Stored) Available() bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	available, err := s.AvailableIn(ctx, s.DB)
	return err == nil && available
}

func (s *Stored) AvailableIn(ctx context.Context, db store.DBTX) (bool, error) {
	sender, err := s.sender(ctx, db)
	return err == nil && sender.Available(), err
}

func (s *Stored) Send(ctx context.Context, to string, purpose Purpose, code string) error {
	sender, err := s.sender(ctx, s.DB)
	if err != nil {
		return ErrUnavailable
	}
	return sender.Send(ctx, to, purpose, code)
}

func (s *Stored) Set(ctx context.Context, tx *sql.Tx, config SMTP) error {
	if config.Password == "" && config.Username != "" {
		previous, ok, err := readStored(ctx, tx)
		if err != nil {
			return err
		}
		if ok && previous.Host == config.Host && previous.Port == config.Port && previous.ImplicitTLS == config.ImplicitTLS && previous.Username == config.Username {
			password, err := s.Cipher.Open(previous.Password, smtpDomain)
			if err != nil {
				return err
			}
			defer clear(password)
			config.Password = string(password)
		}
	}
	cfg, err := NewSMTP(config)
	if err != nil {
		return err
	}
	stored := StoredConfig{Host: cfg.Host, Port: cfg.Port, From: cfg.From, Username: cfg.Username, ImplicitTLS: cfg.ImplicitTLS}
	if cfg.Password != "" {
		stored.Password = s.Cipher.Seal([]byte(cfg.Password), smtpDomain)
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value_json) VALUES('smtp',?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, string(encoded))
	return err
}

func (s *Stored) Clear(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key='smtp'`)
	return err
}
