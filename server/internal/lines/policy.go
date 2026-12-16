package lines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"quietdesk/server/internal/headscale"
)

type Grant struct {
	ID     string
	Source netip.Addr
	Target netip.Addr
	Port   uint16
}

type acl struct {
	Action      string   `json:"action"`
	Source      []string `json:"src"`
	Destination []string `json:"dst"`
}

type policyMembers struct {
	isolation string
	users     []string
}

func (m policyMembers) makePolicy(grants []Grant) string {
	if len(m.users) == 0 {
		grants = nil
	}
	rules := make([]acl, 0, len(m.users)+len(grants))
	add := func(src, dst string) {
		rules = append(rules, acl{Action: "accept", Source: []string{src}, Destination: []string{dst}})
	}
	if m.isolation == AutogroupSelf {
		if len(m.users) > 0 {
			add("autogroup:member", "autogroup:self:*")
		}
	} else {
		for _, name := range m.users {
			add(name+"@", name+"@:*")
		}
	}
	for _, grant := range grants {
		add(grant.Source.String(), net.JoinHostPort(grant.Target.String(), strconv.Itoa(int(grant.Port))))
	}
	// A non-nil, empty ACL list is Headscale's deny-all policy.
	data, _ := json.Marshal(struct {
		ACLs []acl `json:"acls"`
	}{rules})
	return string(data)
}

func (s *Service) policyUsers(ctx context.Context, item Instance) (policyMembers, error) {
	members := policyMembers{isolation: item.Isolation}
	// Retain assignments for re-enabling, but revoke even same-account access while disabled.
	if !item.Enabled {
		return members, nil
	}
	rows, err := s.db.QueryContext(ctx, `WITH members(account_id,name) AS (
		SELECT account_id,hs_user_name FROM account_hs WHERE instance_id=?1 AND hs_user_id NOT LIKE 'pending:%'
		UNION SELECT account_id,user_name FROM hs_migrations WHERE source_id=?1 AND active=1
		UNION SELECT account_id,user_name FROM hs_migrations WHERE target_id=?1 AND active=0 AND target_user_id NOT LIKE 'pending:%'
	) SELECT m.name,COALESCE(json_extract(a.perms_json,'$.platformNetwork'),1)
		FROM members m JOIN accounts a ON a.id=m.account_id ORDER BY m.name`, item.ID)
	if err != nil {
		return policyMembers{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var user string
		var enabled bool
		if err := rows.Scan(&user, &enabled); err != nil {
			return policyMembers{}, err
		}
		if !enabled {
			// autogroup:member also includes retained registrations of disabled accounts.
			members.isolation = Explicit
			continue
		}
		members.users = append(members.users, user)
	}
	return members, rows.Err()
}

// PlatformPermissionChanged returns the policies to refresh after commit. Keep the
// assignment on both sides of a migration, but never revive a revoked session grant.
func (s *Service) PlatformPermissionChanged(ctx context.Context, tx *sql.Tx, account string, enabled bool) ([]string, error) {
	if !enabled {
		if _, err := tx.ExecContext(ctx, `DELETE FROM hs_grants WHERE EXISTS
			(SELECT 1 FROM sessions WHERE id=hs_grants.id AND (viewer_account=?1 OR host_account=?1))`, account); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT instance_id FROM account_hs WHERE account_id=?1
		UNION SELECT source_id FROM hs_migrations WHERE account_id=?1
		UNION SELECT target_id FROM hs_migrations WHERE account_id=?1`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var instances []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		instances = append(instances, id)
	}
	return instances, rows.Err()
}

type policyWorker struct {
	mu            sync.Mutex
	operation     sync.Mutex
	wake          chan struct{}
	updated       chan struct{}
	version       uint64
	applied       uint64
	grants        []Grant
	appliedGrants []Grant
	running       bool
	terminal      error
}

func (s *Service) worker(id string) *policyWorker {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing := s.workers[id]; existing != nil {
		return existing
	}
	item := &policyWorker{wake: make(chan struct{}, 1), updated: make(chan struct{})}
	s.workers[id] = item
	return item
}

func (s *Service) schedule(id string, grants []Grant, replace bool) uint64 {
	item := s.worker(id)
	item.mu.Lock()
	defer item.mu.Unlock()
	if replace {
		item.grants = grants
	}
	item.version++
	if !item.running {
		item.running = true
		go s.runPolicy(id, item)
	}
	select {
	case item.wake <- struct{}{}:
	default:
	}
	return item.version
}

// SetGrants supplies the complete temporary authorization set for the instance.
func (s *Service) SetGrants(ctx context.Context, id string, grants []Grant) (uint64, error) {
	item, err := instance(ctx, s.db, id)
	if err != nil {
		return 0, err
	}
	if len(grants) > 0 && (!item.Enabled || !item.GrantsEnabled || len(grants) > item.MaxActiveGrants) {
		return 0, errors.New("Headscale temporary authorizations are unavailable")
	}
	sorted := slices.Clone(grants)
	slices.SortFunc(sorted, func(a, b Grant) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	for i, grant := range sorted {
		if grant.ID == "" || (i > 0 && sorted[i-1].ID == grant.ID) ||
			!overlayIP(grant.Source) || !overlayIP(grant.Target) || grant.Port == 0 {
			return 0, errors.New("invalid Headscale temporary authorization")
		}
	}
	return s.schedule(id, sorted, true), nil
}

func (s *Service) WaitForPolicy(ctx context.Context, id string, version uint64) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	item := s.worker(id)
	for {
		item.mu.Lock()
		applied, notification, terminated := item.applied, item.updated, item.terminal
		item.mu.Unlock()
		if terminated != nil {
			return terminated
		}
		if applied >= version {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-notification:
		}
	}
}

func (s *Service) SessionGrantApplied(instance, session string) bool {
	item := s.worker(instance)
	item.mu.Lock()
	defer item.mu.Unlock()
	return item.terminal == nil && slices.ContainsFunc(item.appliedGrants, func(grant Grant) bool {
		return grant.ID == session
	})
}

func (s *Service) runPolicy(id string, item *policyWorker) {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-item.wake:
		}
		if !delay(s.ctx, 500*time.Millisecond) {
			return
		}
		backoff := time.Second
		for {
			item.mu.Lock()
			version, applied, grants := item.version, item.applied, item.grants
			item.mu.Unlock()
			if version <= applied {
				break
			}
			item.operation.Lock()
			appliedGrants, err := s.applyPolicy(s.ctx, id, grants)
			if err == nil {
				item.mu.Lock()
				item.applied = version
				item.appliedGrants = appliedGrants
				close(item.updated)
				item.updated = make(chan struct{})
				item.mu.Unlock()
			}
			item.operation.Unlock()
			if errors.Is(err, sql.ErrNoRows) {
				item.mu.Lock()
				item.terminal = err
				close(item.updated)
				item.mu.Unlock()
				return
			}
			if err == nil {
				break
			}
			_, _ = s.db.ExecContext(s.ctx, `UPDATE hs_instances SET health_json=json_set(health_json,'$.policyFailed',json('true')) WHERE id=?`, id)
			if !delay(s.ctx, backoff) {
				return
			}
			backoff = min(2*backoff, 4*time.Second)
		}
	}
}

func (s *Service) applyPolicy(ctx context.Context, id string, grants []Grant) ([]Grant, error) {
	item, err := instance(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	client, err := s.client(item)
	if err != nil {
		return nil, err
	}
	users, err := s.policyUsers(ctx, item.Instance)
	if err != nil {
		return nil, err
	}
	if !item.GrantsEnabled || !item.Enabled {
		grants = nil
	}
	want := users.makePolicy(grants)
	current, err := client.Policy(ctx)
	if err != nil && !errors.Is(err, headscale.ErrPolicyMissing) {
		return nil, err
	}
	var observed string
	if err == nil {
		observed = policyHash(current.Text)
		if current.UpdatedAt == nil || (current.Text != want && !item.ownsPolicy(observed)) {
			return nil, ErrPolicyConfirmation
		}
	}
	if current.Text != want {
		if err := s.stagePolicy(ctx, id, observed, policyHash(want)); err != nil {
			return nil, err
		}
		if err := s.writePolicy(ctx, client, want); err != nil {
			return nil, err
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE hs_instances SET policy_hash=?,policy_pending_hash=NULL,
		health_json=json_set(health_json,'$.policyFailed',json('false')) WHERE id=?`, policyHash(want), id)
	return grants, err
}

func (s *Service) writePolicy(ctx context.Context, client headscale.Client, document string) error {
	start := time.Now()
	err := client.PutPolicy(ctx, document)
	s.policyNanos.Add(uint64(time.Since(start)))
	s.policyWrites.Add(1)
	return err
}

func (s *Service) PolicyMetrics() (writes uint64, elapsed time.Duration) {
	return s.policyWrites.Load(), time.Duration(s.policyNanos.Load())
}

func (s *Service) Healthy(item Instance) bool { return s.available(item) && !item.Health.PolicyFailed }

func (s *Service) stagePolicy(ctx context.Context, id, observed, next string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hs_instances SET policy_hash=COALESCE(NULLIF(?,''),policy_hash),
		policy_pending_hash=? WHERE id=?`, observed, next, id)
	return err
}

func delay(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
