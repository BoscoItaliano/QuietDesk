package abuse

import (
	"context"
	"database/sql"
	"net/netip"
	"strings"
	"unicode"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

func parsePrefix(input string) (netip.Prefix, error) {
	input = strings.TrimSpace(input)
	if addr, err := netip.ParseAddr(input); err == nil && addr.Zone() == "" {
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(input)
	if err != nil {
		return netip.Prefix{}, badInput("请输入有效的 IP 地址或 CIDR 网段")
	}
	if prefix.Addr().Is4In6() {
		if prefix.Bits() < 96 {
			return netip.Prefix{}, badInput("请输入有效的 IPv4 或 IPv6 网段")
		}
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked(), nil
}

func ipFamily(addr netip.Addr) int {
	if addr.Is4() {
		return 4
	}
	return 6
}

func (s *Service) IPBlocked(ctx context.Context, addr netip.Addr) (bool, error) {
	if !addr.IsValid() {
		return false, nil
	}
	addr = addr.Unmap().WithZone("")
	var blocked bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ip_blocks WHERE family=? AND first<=?2 AND last>=?2
		AND (expires_at IS NULL OR expires_at>?3))`, ipFamily(addr), addr.AsSlice(), s.Clock.Now().Unix()).Scan(&blocked)
	return blocked, err
}

func (s *Service) PutIPBlock(ctx context.Context, actor auth.Actor, raw string, expires *int64) error {
	prefix, err := parsePrefix(raw)
	if err != nil {
		return err
	}
	now := s.Clock.Now().Unix()
	if expires != nil && *expires <= now {
		return badInput("封禁到期时间必须在将来")
	}
	first := prefix.Addr()
	last := first.AsSlice()
	for bit := prefix.Bits(); bit < first.BitLen(); bit++ {
		last[bit/8] |= 1 << (7 - bit%8)
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := authorize(ctx, tx, actor, ""); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ip_blocks(prefix,family,first,last,expires_at,created_at) VALUES(?,?,?,?,?,?)
			ON CONFLICT(prefix) DO UPDATE SET expires_at=excluded.expires_at`,
			prefix.String(), ipFamily(first), first.AsSlice(), last, expires, now); err != nil {
			return err
		}
		return s.record(ctx, tx, actor, "abuse.ip.block", prefix.String(), "")
	})
}

func (s *Service) RemoveIPBlock(ctx context.Context, actor auth.Actor, raw string) error {
	prefix, err := parsePrefix(raw)
	if err != nil {
		return err
	}
	return s.removeBlock(ctx, actor, "DELETE FROM ip_blocks WHERE prefix=?", "abuse.ip.unblock", prefix.String())
}

func normalizeDomain(raw string) (string, error) {
	value := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if value == "" || len(value) > 253 {
		return "", badInput("请输入有效的邮箱域名")
	}
	for _, label := range strings.Split(value, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") ||
			strings.ContainsFunc(label, func(r rune) bool { return r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			return "", badInput("请输入有效的邮箱域名")
		}
	}
	return value, nil
}

func (s *Service) PutDomainBlock(ctx context.Context, actor auth.Actor, raw string) error {
	domain, err := normalizeDomain(raw)
	if err != nil {
		return err
	}
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := authorize(ctx, tx, actor, ""); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO email_domain_blocks(domain,created_at) VALUES(?,?) ON CONFLICT(domain) DO NOTHING",
			domain, s.Clock.Now().Unix()); err != nil {
			return err
		}
		return s.record(ctx, tx, actor, "abuse.email_domain.block", domain, "")
	})
}

func (s *Service) RemoveDomainBlock(ctx context.Context, actor auth.Actor, raw string) error {
	domain, err := normalizeDomain(raw)
	if err != nil {
		return err
	}
	return s.removeBlock(ctx, actor, "DELETE FROM email_domain_blocks WHERE domain=?", "abuse.email_domain.unblock", domain)
}

func (s *Service) removeBlock(ctx context.Context, actor auth.Actor, query, action, id string) error {
	return store.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if err := authorize(ctx, tx, actor, ""); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, query, id)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return notFound()
		}
		return s.record(ctx, tx, actor, action, id, "")
	})
}
