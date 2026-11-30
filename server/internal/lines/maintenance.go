package lines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/store"
)

func (s *Service) Run() {
	go s.runMigrationBatches()
	health := time.NewTicker(time.Minute)
	reconcile := time.NewTicker(10 * time.Minute)
	cleanup := time.NewTicker(time.Second)
	defer health.Stop()
	defer reconcile.Stop()
	defer cleanup.Stop()

	for _, id := range s.instanceIDs(s.ctx) {
		s.schedule(id, nil, false)
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-cleanup.C:
			_ = s.Clean(s.ctx)
		case <-health.C:
			for _, id := range s.instanceIDs(s.ctx) {
				_, _ = s.CheckInstance(s.ctx, id)
			}
		case <-reconcile.C:
			for _, id := range s.instanceIDs(s.ctx) {
				_ = s.Reconcile(s.ctx, id)
			}
		}
	}
}

func (s *Service) instanceIDs(ctx context.Context) []string {
	var ids []string
	items, _ := instances(ctx, s.db)
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func (s *Service) CheckInstance(ctx context.Context, id string) (Instance, error) {
	worker := s.worker(id)
	worker.operation.Lock()
	defer worker.operation.Unlock()
	item, err := instance(ctx, s.db, id)
	if err != nil {
		return Instance{}, err
	}
	client, err := s.client(item)
	if err != nil {
		return Instance{}, err
	}
	wasAvailable := s.available(item.Instance)
	version, nodes, upstream := checkUpstream(ctx, client)
	if upstream != nil {
		item.Health.Failures = min(item.Health.Failures+1, 3)
	} else {
		item.Health.Failures, item.Health.Nodes, item.Health.Version = 0, len(nodes), version
	}
	item.Health.CheckedAt = s.clock.Now().Unix()
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := writeHealth(ctx, tx, id, item.Health); err != nil {
			return err
		}
		if wasAvailable != s.available(item.Instance) {
			return s.changed(ctx, tx, id)
		}
		return nil
	})
	return item.Instance, errors.Join(upstream, err)
}

func writeHealth(ctx context.Context, db store.DBTX, id string, health Health) error {
	encoded, err := json.Marshal(health)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "UPDATE hs_instances SET health_json=? WHERE id=?", string(encoded), id)
	return err
}

type cleanupEntry struct {
	instance, owner, username, host, account, device string
}

// Clean processes a bounded batch and leaves failed upstream operations queued.
func (s *Service) Clean(ctx context.Context) error {
	s.cleaning.Lock()
	defer s.cleaning.Unlock()
	keysErr := errors.Join(s.completeMigrations(ctx), s.cleanKeys(ctx))
	rows, err := s.db.QueryContext(ctx, `SELECT instance_id,user_id,user_name,hostname,account_id,device_uuid FROM hs_cleanup
		ORDER BY hostname!='', rowid LIMIT 32`)
	if err != nil {
		return errors.Join(keysErr, err)
	}
	var pending []cleanupEntry
	for rows.Next() {
		var row cleanupEntry
		if err := rows.Scan(&row.instance, &row.owner, &row.username, &row.host, &row.account, &row.device); err != nil {
			rows.Close()
			return errors.Join(keysErr, err)
		}
		pending = append(pending, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return errors.Join(keysErr, err)
	}
	for _, row := range pending {
		keysErr = errors.Join(keysErr, s.cleanOne(ctx, row))
	}
	return keysErr
}

func (s *Service) cleanOne(ctx context.Context, row cleanupEntry) error {
	worker := s.worker(row.instance)
	worker.operation.Lock()
	defer worker.operation.Unlock()
	var stillQueued bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hs_cleanup
		WHERE instance_id=? AND user_id=? AND hostname=?)`, row.instance, row.owner, row.host).Scan(&stillQueued); err != nil || !stillQueued {
		return err
	}
	var keysOutstanding bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hs_issued_keys
		WHERE instance_id=? AND account_id=? AND revoke=1 AND (?='' OR device_uuid=?))`,
		row.instance, row.account, row.device, row.device).Scan(&keysOutstanding); err != nil || keysOutstanding {
		return err
	}
	item, err := instance(ctx, s.db, row.instance)
	if err != nil {
		return err
	}
	client, err := s.client(item)
	if err != nil {
		return err
	}
	users, err := client.Users(ctx, row.username)
	if err != nil {
		return err
	}
	for _, user := range users {
		if user.Name != row.username || !headscale.ValidID(user.ID) ||
			(row.owner != user.ID && !strings.HasPrefix(row.owner, "pending:")) {
			continue
		}
		nodes, err := client.Nodes(ctx, row.username)
		if err != nil {
			return err
		}
		for _, node := range nodes {
			if node.User != nil && node.User.ID == user.ID && headscale.ValidID(node.ID) &&
				(row.host == "" || node.Name == row.host) {
				if err := client.DeleteNode(ctx, node.ID); err != nil && !headscale.IsNotFound(err) {
					return err
				}
			}
		}
		if row.host == "" {
			if err := client.DeleteUser(ctx, user.ID); err != nil && !headscale.IsNotFound(err) {
				return err
			}
		}
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM hs_cleanup WHERE instance_id=? AND user_id=? AND hostname=?`,
		row.instance, row.owner, row.host)
	if err == nil && row.host == "" {
		s.schedule(row.instance, nil, false)
	}
	return err
}

func (s *Service) cleanKeys(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM hs_issued_keys WHERE expires_at<=?", s.clock.Now().Unix()); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT instance_id,key_id FROM hs_issued_keys WHERE revoke=1 ORDER BY rowid LIMIT 32")
	if err != nil {
		return err
	}
	type keyRef struct{ instance, key string }
	var batch []keyRef
	for rows.Next() {
		var entry keyRef
		if err := rows.Scan(&entry.instance, &entry.key); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, entry)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var failures error
	for _, entry := range batch {
		item, err := instance(ctx, s.db, entry.instance)
		if err == nil {
			var client headscale.Client
			client, err = s.client(item)
			if err == nil {
				err = client.DeleteKey(ctx, entry.key)
			}
		}
		if err == nil || headscale.IsNotFound(err) {
			_, err = s.db.ExecContext(ctx, "DELETE FROM hs_issued_keys WHERE instance_id=? AND key_id=?", entry.instance, entry.key)
		}
		failures = errors.Join(failures, err)
	}
	return failures
}

func (s *Service) currentOrphans(ctx context.Context, id string, nodes []headscale.Node) ([]Orphan, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n.hs_node_id,'','' FROM device_nodes n
		JOIN devices d ON d.uuid=n.device_uuid AND n.account_id=d.account_id
		JOIN account_hs a ON a.account_id=d.account_id AND a.instance_id=n.hs_instance_id
		WHERE n.line_id='platform' AND n.hs_instance_id=?1 AND n.verified=1 AND d.status='active'
		UNION SELECT n.node_id,m.source_user_id,n.hostname FROM hs_migration_nodes n JOIN hs_migrations m ON m.account_id=n.account_id
		WHERE m.source_id=?1 AND m.active=1 AND n.state=0`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	registered := map[string]bool{}
	migrating := map[[2]string]bool{}
	for rows.Next() {
		var id, user, host string
		if err := rows.Scan(&id, &user, &host); err != nil {
			return nil, err
		}
		registered[id] = true
		if user != "" {
			migrating[[2]string{user, host}] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	orphans := []Orphan{}
	for _, node := range nodes {
		if node.User != nil && strings.HasPrefix(node.User.Name, "qd-") &&
			headscale.ValidID(node.ID) && !registered[node.ID] && !migrating[[2]string{node.User.ID, node.Name}] {
			orphans = append(orphans, Orphan{ID: node.ID, Hostname: node.Name, User: node.User.Name})
		}
	}
	sort.Slice(orphans, func(i, j int) bool { return orphans[i].ID < orphans[j].ID })
	return orphans, nil
}

func (s *Service) Reconcile(ctx context.Context, id string) error {
	return s.orphans(ctx, id, "")
}

func (s *Service) ClearOrphan(ctx context.Context, instanceID, nodeID string) error {
	if !headscale.ValidID(nodeID) {
		return sql.ErrNoRows
	}
	return s.orphans(ctx, instanceID, nodeID)
}

func (s *Service) orphans(ctx context.Context, id, deleteID string) error {
	worker := s.worker(id)
	worker.operation.Lock()
	defer worker.operation.Unlock()
	item, err := instance(ctx, s.db, id)
	if err != nil {
		return err
	}
	client, err := s.client(item)
	if err != nil {
		return err
	}
	nodes, err := client.Nodes(ctx, "")
	if err != nil {
		return err
	}
	orphans, err := s.currentOrphans(ctx, id, nodes)
	if err != nil {
		return err
	}
	if deleteID != "" {
		found := false
		for i, node := range orphans {
			if node.ID == deleteID {
				if err := client.DeleteNode(ctx, node.ID); err != nil && !headscale.IsNotFound(err) {
					return err
				}
				orphans = append(orphans[:i], orphans[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			return sql.ErrNoRows
		}
	}
	item.Health.Orphans = orphans
	return writeHealth(ctx, s.db, id, item.Health)
}
