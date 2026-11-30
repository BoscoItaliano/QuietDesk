package lines

import (
	"context"
	"database/sql"
	"net/netip"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/lineprovider"
	"quietdesk/server/internal/store"
)

type personalIssuer func(ctx context.Context, cfg lineprovider.Config, allowed []netip.Prefix) (lineprovider.Lease, error)
type personalRevoker func(ctx context.Context, cfg lineprovider.Config, allowed []netip.Prefix, lease lineprovider.Lease) error

func providerConfig(item PersonalLine, values personalSecret) lineprovider.Config {
	return lineprovider.Config{Kind: item.Kind, ControlURL: item.ControlURL, APIKey: values.APIKey,
		User: values.User, ClientID: values.ClientID, ClientSecret: values.ClientSecret, Tags: values.Tags}
}

func (s *Service) validateManaged(ctx context.Context, actor auth.Actor, item PersonalLine, values personalSecret, access personalAccess) error {
	allowed, err := access.allowlist()
	if err != nil {
		return err
	}
	cfg := providerConfig(item, values)
	lease, issueErr := s.issuePersonalKey(ctx, cfg, allowed)
	var revokeErr, auditErr error
	if issueErr == nil || lease.CanRevoke() {
		revokeErr, auditErr = s.discardPersonalKey(ctx, actor, item, cfg, allowed, lease, "validation")
	}
	if revokeErr != nil {
		return auth.Reject(wire.CodeUpstreamError, "试签密钥作废失败："+revokeErr.Error())
	}
	if issueErr != nil {
		return auth.Reject(wire.CodeUpstreamError, "试签失败："+issueErr.Error())
	}
	return auditErr
}

func (s *Service) EnrollPersonal(ctx context.Context, actor auth.Actor, id string) (wire.LineEnrollResponse, error) {
	var item storedPersonal
	var access personalAccess
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		item, err = s.loadUsablePersonal(ctx, tx, actor, id)
		if err != nil || item.Enrollment != managed {
			return err
		}
		access, err = readPersonalAccess(ctx, tx, actor.AccountID)
		return err
	})
	if err != nil {
		return wire.LineEnrollResponse{}, err
	}
	if item.Enrollment == interactive {
		return wire.LineEnrollResponse{Mode: "interactive"}, nil
	}
	values, err := s.personalCredentials(actor.AccountID, item)
	if err != nil {
		return wire.LineEnrollResponse{}, err
	}
	if item.Enrollment == sharedKey {
		return wire.LineEnrollResponse{Mode: "authKey", AuthKey: values.SharedKey,
			ExpiresAt: *item.CredentialExpiresAt, ControlURL: item.ControlURL}, nil
	}
	return s.enrollManaged(ctx, actor, item, values, access)
}

func (s *Service) enrollManaged(ctx context.Context, actor auth.Actor, item storedPersonal, values personalSecret,
	access personalAccess) (wire.LineEnrollResponse, error) {
	allowed, err := access.allowlist()
	if err != nil {
		return wire.LineEnrollResponse{}, err
	}
	cfg := providerConfig(item.PersonalLine, values)
	lease, err := s.issuePersonalKey(ctx, cfg, allowed)
	if err != nil {
		if lease.CanRevoke() {
			_, _ = s.discardPersonalKey(ctx, actor, item.PersonalLine, cfg, allowed, lease, "incomplete")
		}
		return wire.LineEnrollResponse{}, auth.Reject(wire.CodeUpstreamError, "个人线路签发密钥失败："+err.Error())
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = s.auditPersonal(finish, s.db, actor, item.PersonalLine, "personal.line.issue",
		map[string]any{"kind": item.Kind, "purpose": "enrollment"})
	if err == nil {
		err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			current, err := s.loadUsablePersonal(ctx, tx, actor, item.ID)
			if err != nil {
				return err
			}
			if current.revision != item.revision {
				return auth.Reject(wire.CodeLineUnavailable, "个人线路已更新，请刷新后重试")
			}
			return nil
		})
	}
	if err != nil {
		cleanup, release := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer release()
		if revokeErr := s.revokePersonalKey(cleanup, cfg, allowed, lease); revokeErr != nil {
			s.recordFailedPersonalRevoke(ctx, actor, item.PersonalLine)
		}
		return wire.LineEnrollResponse{}, err
	}
	return wire.LineEnrollResponse{Mode: "authKey", AuthKey: lease.Key, ExpiresAt: lease.ExpiresAt,
		ControlURL: item.ControlURL}, nil
}

func (s *Service) discardPersonalKey(ctx context.Context, actor auth.Actor, item PersonalLine, cfg lineprovider.Config,
	allowed []netip.Prefix, lease lineprovider.Lease, purpose string) (error, error) {
	cleanup, release := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer release()
	revokeErr := s.revokePersonalKey(cleanup, cfg, allowed, lease)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	auditErr := s.auditPersonal(finish, s.db, actor, item, "personal.line.issue",
		map[string]any{"kind": item.Kind, "purpose": purpose, "revoked": revokeErr == nil})
	return revokeErr, auditErr
}

func (s *Service) recordFailedPersonalRevoke(ctx context.Context, actor auth.Actor, item PersonalLine) {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = s.auditPersonal(finish, s.db, actor, item, "personal.line.revoke_failed", map[string]any{"kind": item.Kind})
}
