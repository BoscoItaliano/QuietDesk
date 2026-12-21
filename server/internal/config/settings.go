package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/store"
)

const (
	DefaultCertTTL          = 7 * 24 * 60 * 60
	DefaultPresenceInterval = 30
	DefaultMaxDevices       = 10
)

type Bucket struct {
	Count   int `json:"count"`
	Seconds int `json:"seconds"`
}

func (b Bucket) Window() time.Duration { return time.Duration(b.Seconds) * time.Second }

type Limits struct {
	LoginIP                 Bucket `json:"loginIP"`
	LoginFailures           Bucket `json:"loginFailures"`
	RegisterIP              Bucket `json:"registerIP"`
	MailPerAddress          Bucket `json:"mailPerAddress"`
	DeviceCodeIP            Bucket `json:"deviceCodeIP"`
	DeviceAPI               Bucket `json:"deviceAPI"`
	SessionAccount          Bucket `json:"sessionAccount"`
	SessionTarget           Bucket `json:"sessionTarget"`
	SessionDevice           Bucket `json:"sessionDevice"`
	SessionIP               Bucket `json:"sessionIP"`
	SessionConcurrent       int    `json:"sessionConcurrent"`
	SessionFailureThreshold int    `json:"sessionFailureThreshold"`
	SessionSuspendSeconds   int    `json:"sessionSuspendSeconds"`
	Enrollment              Bucket `json:"enrollment"`
	ReportAccount           int    `json:"reportAccount"`
}

type Settings struct {
	PublicURL             string                   `json:"publicURL,omitempty"`
	AuditDays             int                      `json:"auditDays"`
	SessionDays           int                      `json:"sessionDays,omitempty"`
	EventHours            int                      `json:"eventHours"`
	TokenHours            int                      `json:"tokenHours"`
	Registration          string                   `json:"registration"`
	Policy                wire.ServerPolicy        `json:"policy"`
	Limits                Limits                   `json:"limits"`
	POWBits               int                      `json:"powBits"`
	POWOverrides          POWOverrides             `json:"powOverrides,omitzero"`
	PlatformRelay         bool                     `json:"platformRelay"`
	PlatformRelayList     bool                     `json:"platformRelayList,omitempty"`
	ClientRouteSwitch     bool                     `json:"clientRouteSwitch,omitempty"`
	Relay                 RelayPolicy              `json:"relay"`
	PublicNetwork         wire.PublicNetworkPolicy `json:"publicNetwork,omitzero"`
	TemporaryAssist       bool                     `json:"temporaryAssist,omitempty"`
	IDConnect             bool                     `json:"idConnect"`
	PersonalLines         bool                     `json:"personalLines"`
	PersonalLineAllowlist []string                 `json:"personalLineAllowlist,omitempty"`
	TwoFactorPolicy       string                   `json:"twoFactorPolicy,omitempty"`
}

type RelayPolicy struct {
	Kbps       int64 `json:"kbps"`
	DailyBytes int64 `json:"dailyBytes"`
}

func Defaults() Settings {
	return Settings{
		AuditDays:       90,
		EventHours:      24,
		TokenHours:      24,
		TwoFactorPolicy: TwoFactorOff,
		Registration:    wire.RegistrationClosed,
		PlatformRelay:   true,
		IDConnect:       true,
		Policy: wire.ServerPolicy{
			CertTTL:          DefaultCertTTL,
			PresenceInterval: DefaultPresenceInterval,
			MinClient: map[string]string{
				"macos": "", "windows": "", "ios": "", "android": "",
			},
		},
		Limits: Limits{
			LoginIP: Bucket{10, 60}, LoginFailures: Bucket{5, 15 * 60},
			RegisterIP: Bucket{5, 3600}, MailPerAddress: Bucket{5, 3600},
			DeviceCodeIP: Bucket{20, 3600}, DeviceAPI: Bucket{600, 60},
			SessionAccount: Bucket{20, 3600}, SessionTarget: Bucket{6, 3600}, SessionConcurrent: 3,
			SessionDevice: Bucket{20, 3600}, SessionIP: Bucket{120, 3600},
			SessionFailureThreshold: 10, SessionSuspendSeconds: 86400,
			Enrollment: Bucket{12, 3600}, ReportAccount: 10,
		},
		POWBits: 18,
	}
}

func (s Settings) ConnectionDays() int {
	if s.SessionDays > 0 {
		return s.SessionDays
	}
	return s.AuditDays
}

func Read(ctx context.Context, db store.DBTX) (Settings, error) {
	settings := Defaults()
	var data string
	err := db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key='server'`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return Settings{}, err
	}
	if err := json.Unmarshal([]byte(data), &settings); err != nil {
		return Settings{}, fmt.Errorf("decode server settings: %w", err)
	}
	return settings, nil
}

func Update(ctx context.Context, db *sql.DB, change func(*Settings) error) error {
	return store.Transaction(ctx, db, func(tx *sql.Tx) error { return UpdateTx(ctx, tx, change) })
}

func UpdateTx(ctx context.Context, tx *sql.Tx, change func(*Settings) error) error {
	settings, err := Read(ctx, tx)
	if err != nil {
		return err
	}
	if err := change(&settings); err != nil {
		return err
	}
	if err := settings.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value_json) VALUES ('server', ?)
		ON CONFLICT (key) DO UPDATE SET value_json=excluded.value_json`, string(data))
	return err
}

func (s Settings) Origin(fallback string) string {
	if s.PublicURL != "" {
		return s.PublicURL
	}
	return fallback
}

func (s Settings) validate() error {
	switch s.TwoFactorPolicy {
	case TwoFactorOff, TwoFactorAdmins, TwoFactorAll:
	default:
		return errors.New("invalid two-factor policy")
	}
	if s.PublicURL != "" && !wire.ValidServerURL(s.PublicURL, true) {
		return errors.New("invalid public server origin")
	}
	if s.AuditDays < 1 || s.AuditDays > 3650 {
		return errors.New("invalid audit retention")
	}
	switch s.Registration {
	case wire.RegistrationClosed, wire.RegistrationInvite, wire.RegistrationOpen:
	default:
		return errors.New("invalid registration policy")
	}
	if s.Policy.CertTTL < 24*60*60 || s.Policy.CertTTL > 30*24*60*60 || s.Policy.PresenceInterval <= 0 {
		return errors.New("invalid certificate or presence policy")
	}
	if s.Policy.IDConnect != nil && !s.Policy.IDConnect.Valid() {
		return errors.New("invalid device ID security policy")
	}
	if !validPOWDifficulty(s.POWBits) || !s.POWOverrides.valid() {
		return errors.New("invalid proof-of-work difficulty")
	}
	if s.Limits.ReportAccount < 1 || s.Limits.ReportAccount > 100000 {
		return errors.New("invalid daily report limit")
	}
	if s.Relay.Kbps < 0 || s.Relay.DailyBytes < 0 {
		return errors.New("invalid relay usage policy")
	}
	if !s.PublicNetwork.Valid() {
		return errors.New("invalid public network routing policy")
	}
	for _, bucket := range []Bucket{
		s.Limits.LoginIP, s.Limits.LoginFailures, s.Limits.RegisterIP, s.Limits.MailPerAddress,
		s.Limits.DeviceCodeIP, s.Limits.DeviceAPI, s.Limits.SessionAccount, s.Limits.SessionTarget,
		s.Limits.SessionDevice, s.Limits.SessionIP, s.Limits.Enrollment,
	} {
		if bucket.Count < 1 || bucket.Seconds < 1 || bucket.Seconds > 365*24*60*60 {
			return errors.New("invalid rate limit")
		}
	}
	if s.Limits.SessionConcurrent < 1 {
		return errors.New("invalid maximum of concurrent sessions")
	}
	if s.Limits.SessionFailureThreshold < 1 || s.Limits.SessionFailureThreshold > 100000 ||
		s.Limits.SessionSuspendSeconds < 1 || s.Limits.SessionSuspendSeconds > 365*86400 {
		return errors.New("invalid session suspension policy")
	}
	return nil
}

const (
	TwoFactorOff    = "off"
	TwoFactorAdmins = "admins"
	TwoFactorAll    = "all"
)

func (s Settings) RequireTOTP(role string) bool {
	return s.TwoFactorPolicy == TwoFactorAll ||
		s.TwoFactorPolicy == TwoFactorAdmins && (role == "admin" || role == "superadmin")
}
