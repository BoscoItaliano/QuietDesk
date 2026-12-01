package lines

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/events"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/store"
)

const migrationWindow = 30 * 24 * time.Hour

type Migration struct {
	Account, Username        string
	Source, Target           string
	SourceName, TargetName   string
	StartedAt, Deadline      int64
	Active                   bool
	Retained, Moved, Revoked int
}

type migrationPlan struct {
	account, source, target, sourceUser, targetUser, name string
	active                                                bool
}

func getMigration(ctx context.Context, db store.DBTX, account string) (migrationPlan, error) {
	m := migrationPlan{account: account}
	err := db.QueryRowContext(ctx, `SELECT source_id,target_id,source_user_id,target_user_id,user_name,active
		FROM hs_migrations WHERE account_id=?`, account).Scan(&m.source, &m.target, &m.sourceUser, &m.targetUser, &m.name, &m.active)
	return m, err
}

func (s *Service) SetDrain(ctx context.Context, id string, drain bool) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	result, err := s.db.ExecContext(ctx, "UPDATE hs_instances SET drain=? WHERE id=?", drain, id)
	if err != nil {
		return err
	}
	if updated, err := result.RowsAffected(); err != nil {
		return err
	} else if updated == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Service) Migrations(ctx context.Context) ([]Migration, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.account_id,a.username,m.source_id,m.target_id,old.name,new.name,
		m.started_at,m.deadline,m.active,COALESCE(sum(n.state=0),0),COALESCE(sum(n.state=1),0),COALESCE(sum(n.state=2),0)
		FROM hs_migrations m JOIN accounts a ON a.id=m.account_id
		JOIN hs_instances old ON old.id=m.source_id JOIN hs_instances new ON new.id=m.target_id
		LEFT JOIN hs_migration_nodes n ON n.account_id=m.account_id
		GROUP BY m.account_id ORDER BY m.started_at,a.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Migration
	for rows.Next() {
		var m Migration
		if err := rows.Scan(&m.Account, &m.Username, &m.Source, &m.Target, &m.SourceName, &m.TargetName, &m.StartedAt,
			&m.Deadline, &m.Active, &m.Retained, &m.Moved, &m.Revoked); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

func (s *Service) MigrationAccount(ctx context.Context, source, username string) (string, error) {
	var account string
	err := s.db.QueryRowContext(ctx, `SELECT a.id FROM account_hs h JOIN accounts a ON a.id=h.account_id
		WHERE h.instance_id=? AND a.status='active' AND a.username=?`, source, strings.ToLower(strings.TrimSpace(username))).Scan(&account)
	return account, err
}

// Migrate reports whether the account's assignment was committed even if old policy read-back failed.
func (s *Service) Migrate(ctx context.Context, account, source, target string) (bool, error) {
	if account == "" || source == "" || target == "" || source == target {
		return false, auth.Reject(wire.CodeBadRequest, "请选择账号及不同的来源和目标实例")
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	old, err := instance(ctx, s.db, source)
	if err != nil {
		return false, err
	}
	destination, err := instance(ctx, s.db, target)
	if err != nil {
		return false, err
	}
	if old.ControlURL == destination.ControlURL {
		return false, auth.Reject(wire.CodeBadRequest, "目标实例需要不同的设备控制地址")
	}
	m, err := getMigration(ctx, s.db, account)
	switch {
	case err == nil:
		if m.source != source || m.target != target || m.active {
			return false, auth.Reject(wire.CodeNotAllowed, "该账号已有进行中的迁移")
		}
	case errors.Is(err, sql.ErrNoRows):
		m = migrationPlan{account: account, source: source, target: target}
	default:
		return false, err
	}
	if !s.acceptsAssignment(destination, m.name != "") {
		return false, auth.Reject(wire.CodeCapacity, "目标实例已停用、正在停止分配或容量不足")
	}
	m, err = s.prepareMigration(ctx, destination, m)
	if err != nil {
		return false, err
	}
	if err := s.WaitForPolicy(ctx, target, s.schedule(target, nil, false)); err != nil {
		return false, upstreamError()
	}
	unlock := s.lockMigrationInstances(source, target)
	sourceClient, err := s.client(old)
	if err != nil {
		unlock()
		return false, err
	}
	sourceNodes, err := sourceClient.Nodes(ctx, m.name)
	if err != nil {
		unlock()
		return false, upstreamError()
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := expectMigrationAssignment(ctx, tx, m); err != nil {
			return err
		}
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT status='active' FROM accounts WHERE id=?", account).Scan(&active); err != nil {
			return err
		}
		if !active {
			return auth.Reject(wire.CodeNotAllowed, "账号当前已停用")
		}
		item, err := instance(ctx, tx, target)
		if err != nil {
			return err
		}
		if !s.acceptsAssignment(item, true) {
			return auth.Reject(wire.CodeCapacity, "目标实例已停用、正在停止分配或容量不足")
		}
		if err := s.retainMigrationNodes(ctx, tx, m, sourceNodes); err != nil {
			return err
		}
		if err := s.switchAssignment(ctx, tx, m, true); err != nil {
			return err
		}
		now := s.clock.Now()
		result, err := tx.ExecContext(ctx, "UPDATE hs_migrations SET active=1,started_at=?,deadline=? WHERE account_id=? AND active=0",
			now.Unix(), now.Add(migrationWindow).Unix(), account)
		return expectMigrationUpdate(result, err)
	})
	unlock()
	if err != nil {
		return false, err
	}
	return true, s.ensureMigrationPolicy(ctx, source)
}

func (s *Service) retainMigrationNodes(ctx context.Context, tx *sql.Tx, m migrationPlan, nodes []headscale.Node) error {
	for _, node := range nodes {
		if node.User == nil || node.User.ID != m.sourceUser || !headscale.ValidID(node.ID) {
			continue
		}
		rawNID, ok := strings.CutPrefix(node.Name, "qd-")
		nid, err := strconv.Atoi(rawNID)
		if !ok || err != nil || rawNID != strconv.Itoa(nid) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO hs_migration_nodes(account_id,device_uuid,device_epoch,hostname,node_id)
			SELECT account_id,uuid,presence_epoch,?,? FROM devices WHERE account_id=? AND nid=? AND status='active'`,
			node.Name, node.ID, m.account, nid); err != nil {
			return err
		}
	}
	// An issued key can still enroll while the source is being fenced and revoked.
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO hs_migration_nodes(account_id,device_uuid,device_epoch,hostname,node_id)
		SELECT d.account_id,d.uuid,d.presence_epoch,'qd-' || d.nid,'' FROM hs_issued_keys k
		JOIN devices d ON d.uuid=k.device_uuid AND d.account_id=k.account_id AND d.status='active'
		WHERE k.account_id=? AND k.instance_id=? AND k.revoke=0 AND k.expires_at>?`, m.account, m.source, s.clock.Now().Unix())
	return err
}

func (s *Service) prepareMigration(ctx context.Context, destination storedInstance, m migrationPlan) (migrationPlan, error) {
	worker := s.worker(m.target)
	worker.operation.Lock()
	defer worker.operation.Unlock()
	a, err := readAssignmentForInstance(ctx, s.db, m.account, m.source)
	if err != nil {
		return m, err
	}
	if a.instance != m.source || !headscale.ValidID(a.userID) {
		return m, auth.Reject(wire.CodeNotAllowed, "账号尚未完成来源实例的分配")
	}
	if _, targetErr := readAssignmentForInstance(ctx, s.db, m.account, m.target); targetErr == nil {
		return m, auth.Reject(wire.CodeNotAllowed, "账号已接入目标实例，无需迁移")
	} else if !errors.Is(targetErr, sql.ErrNoRows) {
		return m, targetErr
	}
	if headscale.ValidID(m.targetUser) {
		return m, nil
	}
	client, err := s.client(destination)
	if err != nil {
		return m, err
	}
	users, err := client.Users(ctx, a.userName)
	if err != nil || len(users) > 1 {
		return m, upstreamError()
	}
	if m.name == "" {
		var pendingDeletion bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hs_cleanup WHERE instance_id=? AND user_name=?)`,
			m.target, a.userName).Scan(&pendingDeletion); err != nil {
			return m, err
		}
		if len(users) != 0 || pendingDeletion {
			return m, auth.Reject(wire.CodeNotAllowed, "目标实例有同名用户或正在清理旧用户，请稍后核对")
		}
		m.name, m.sourceUser, m.targetUser = a.userName, a.userID, "pending:"+m.account
		now := s.clock.Now()
		_, err := s.db.ExecContext(ctx, `INSERT INTO hs_migrations
			(account_id,source_id,target_id,source_user_id,target_user_id,user_name,started_at,deadline) VALUES(?,?,?,?,?,?,?,?)`,
			m.account, m.source, m.target, m.sourceUser, m.targetUser, m.name, now.Unix(), now.Add(migrationWindow).Unix())
		if err != nil {
			return m, err
		}
	}
	var user headscale.User
	if len(users) == 1 {
		user = users[0]
	} else {
		user, err = client.CreateUser(ctx, a.userName)
	}
	if err != nil || user.Name != m.name || !headscale.ValidID(user.ID) {
		return m, upstreamError()
	}
	result, err := s.db.ExecContext(ctx, "UPDATE hs_migrations SET target_user_id=? WHERE account_id=? AND target_user_id=? AND active=0",
		user.ID, m.account, m.targetUser)
	if err := expectMigrationUpdate(result, err); err != nil {
		return m, err
	}
	m.targetUser = user.ID
	return m, nil
}

// Rollback cancels an unfinished migration and preserves registrations still at the source.
func (s *Service) Rollback(ctx context.Context, account string) (bool, error) {
	s.changes.Lock()
	defer s.changes.Unlock()
	m, err := getMigration(ctx, s.db, account)
	if err != nil {
		return false, err
	}
	unlock := s.lockMigrationInstances(m.source, m.target)
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := expectMigrationAssignment(ctx, tx, m); err != nil {
			return err
		}
		if m.active {
			if _, err := tx.ExecContext(ctx, `DELETE FROM hs_cleanup WHERE instance_id=? AND user_id=? AND hostname IN (
				SELECT n.hostname FROM hs_migration_nodes n JOIN devices d ON d.uuid=n.device_uuid
					AND d.account_id=n.account_id AND d.presence_epoch=n.device_epoch AND d.status='active'
				WHERE n.account_id=? AND n.state=1)`, m.source, m.sourceUser, m.account); err != nil {
				return err
			}
			if err := s.switchAssignment(ctx, tx, m, false); err != nil {
				return err
			}
		}
		return discardMigration(ctx, tx, m.account, m.target, m.targetUser, m.name)
	})
	unlock()
	if err != nil {
		return false, err
	}
	return true, s.ensureMigrationPolicy(ctx, m.target)
}

func expectMigrationAssignment(ctx context.Context, db store.DBTX, m migrationPlan) error {
	wanted := assignment{instance: m.source, userID: m.sourceUser, userName: m.name}
	if m.active {
		wanted.instance, wanted.userID = m.target, m.targetUser
	}
	a, err := readAssignmentForInstance(ctx, db, m.account, wanted.instance)
	if err != nil {
		return err
	}
	if a != wanted {
		return auth.Reject(wire.CodeNotAllowed, "账号分配已变化，请刷新后重试")
	}
	return nil
}

func (s *Service) lockMigrationInstances(source, target string) func() {
	ids := []string{source, target}
	slices.Sort(ids)
	first, second := s.worker(ids[0]), s.worker(ids[1])
	first.operation.Lock()
	second.operation.Lock()
	return func() {
		second.operation.Unlock()
		first.operation.Unlock()
	}
}

func (s *Service) switchAssignment(ctx context.Context, tx *sql.Tx, m migrationPlan, forward bool) error {
	old, next, user := m.source, m.target, m.targetUser
	if !forward {
		old, next, user = m.target, m.source, m.sourceUser
	}
	updates := []struct {
		query string
		args  []any
	}{
		{"UPDATE account_hs SET instance_id=?,hs_user_id=? WHERE account_id=? AND instance_id=?", []any{next, user, m.account, old}},
		{"DELETE FROM device_nodes WHERE hs_instance_id=? AND account_id=?", []any{old, m.account}},
		{"UPDATE hs_issued_keys SET revoke=1 WHERE instance_id=? AND account_id=?", []any{old, m.account}},
		{`DELETE FROM hs_grants WHERE instance_id=? AND id IN
			(SELECT id FROM sessions WHERE viewer_account=? UNION SELECT id FROM sessions WHERE host_account=?)`, []any{old, m.account, m.account}},
	}
	for _, update := range updates {
		if _, err := tx.ExecContext(ctx, update.query, update.args...); err != nil {
			return err
		}
	}
	revision, err := bumpRevision(ctx, tx)
	if err != nil || s.events == nil {
		return err
	}
	if err := s.events.Publish(ctx, tx, events.Notification{AccountID: m.account,
		Type: wire.EventLinesChanged, Data: wire.RevisionEvent{Rev: revision}}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, events.Notification{AccountID: m.account, Type: wire.EventDirectoryChanged})
}

func expectMigrationUpdate(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err == nil && rows != 1 {
		return auth.Reject(wire.CodeNotAllowed, "迁移已更新，请刷新后重试")
	}
	return err
}

func discardMigration(ctx context.Context, tx *sql.Tx, account, instance, user, name string) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO hs_cleanup(instance_id,user_id,user_name,account_id)
		VALUES(?,?,?,?)`, instance, user, name, account); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM hs_migrations WHERE account_id=?", account)
	return err
}

func (s *Service) ensureMigrationPolicy(ctx context.Context, id string) error {
	version, err := s.SyncSessionGrants(ctx, id)
	if err != nil {
		return err
	}
	return s.WaitForPolicy(ctx, id, version)
}

func confirmMigrationNode(ctx context.Context, tx *sql.Tx, actor auth.Actor, target string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO hs_cleanup(instance_id,user_id,user_name,hostname,account_id,device_uuid)
		SELECT m.source_id,m.source_user_id,m.user_name,n.hostname,n.account_id,n.device_uuid
		FROM hs_migration_nodes n JOIN hs_migrations m ON m.account_id=n.account_id
		WHERE n.account_id=? AND n.device_uuid=? AND n.state=0 AND m.active=1 AND m.target_id=?`,
		actor.AccountID, actor.DeviceUUID, target)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE hs_migration_nodes SET state=1 WHERE account_id=? AND device_uuid=? AND state=0
		AND EXISTS(SELECT 1 FROM hs_migrations m WHERE m.account_id=? AND m.active=1 AND m.target_id=?)`,
		actor.AccountID, actor.DeviceUUID, actor.AccountID, target)
	return err
}

func (s *Service) completeMigrations(ctx context.Context) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT account_id,source_id,target_id,source_user_id,target_user_id,user_name,active
		FROM hs_migrations m WHERE deadline<=? OR (active=1
		AND NOT EXISTS(SELECT 1 FROM hs_migration_nodes n WHERE n.account_id=m.account_id AND n.state=0))
		ORDER BY deadline LIMIT 32`, s.clock.Now().Unix())
	if err != nil {
		return err
	}
	var done []migrationPlan
	for rows.Next() {
		var m migrationPlan
		if err := rows.Scan(&m.account, &m.source, &m.target, &m.sourceUser, &m.targetUser, &m.name, &m.active); err != nil {
			rows.Close()
			return err
		}
		done = append(done, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var failures error
	for _, m := range done {
		id, user := m.target, m.targetUser
		if m.active {
			id, user = m.source, m.sourceUser
		}
		err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			if _, err := getMigration(ctx, tx, m.account); errors.Is(err, sql.ErrNoRows) {
				return nil
			} else if err != nil {
				return err
			}
			return discardMigration(ctx, tx, m.account, id, user, m.name)
		})
		if err == nil {
			s.schedule(id, nil, false)
		}
		failures = errors.Join(failures, err)
	}
	return failures
}
