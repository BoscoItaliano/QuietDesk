package lines

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/store"
)

type MigrationBatch struct {
	ID, StartedAt                   int64
	Source, Target                  string
	Pending, Moved, Partial, Failed int
}

func (s *Service) MigrationBatches(ctx context.Context) ([]MigrationBatch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.id,b.started_at,COALESCE(old.name,b.source_id),COALESCE(new.name,b.target_id),
		COALESCE(sum(a.account_id IS NOT NULL AND a.outcome IS NULL),0),COALESCE(sum(a.outcome='moved'),0),
		COALESCE(sum(a.outcome='partial'),0),COALESCE(sum(a.outcome='failed'),0)
		FROM hs_migration_batches b LEFT JOIN hs_instances old ON old.id=b.source_id LEFT JOIN hs_instances new ON new.id=b.target_id
		LEFT JOIN hs_migration_batch_accounts a ON a.batch_id=b.id GROUP BY b.id ORDER BY b.id DESC LIMIT 12`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batches []MigrationBatch
	for rows.Next() {
		var batch MigrationBatch
		if err := rows.Scan(&batch.ID, &batch.StartedAt, &batch.Source, &batch.Target,
			&batch.Pending, &batch.Moved, &batch.Partial, &batch.Failed); err != nil {
			return nil, err
		}
		batches = append(batches, batch)
	}
	return batches, rows.Err()
}

func (s *Service) QueueMigrationBatch(ctx context.Context, source, target string) (int64, error) {
	if source == "" || target == "" || source == target {
		return 0, auth.Reject(wire.CodeBadRequest, "请选择不同的来源和目标实例")
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	var id int64
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		old, err := instance(ctx, tx, source)
		if err != nil {
			return err
		}
		destination, err := instance(ctx, tx, target)
		if err != nil {
			return err
		}
		if old.ControlURL == destination.ControlURL || !s.acceptsAssignment(destination, false) {
			return auth.Reject(wire.CodeNotAllowed, "目标实例不可用或容量不足")
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO hs_migration_batches(source_id,target_id,started_at)
			VALUES(?,?,?) ON CONFLICT DO NOTHING RETURNING id`, source, target, s.clock.Now().Unix()).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Reject(wire.CodeNotAllowed, "来源实例已有进行中的批量迁移")
		}
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO hs_migration_batch_accounts(batch_id,account_id)
			SELECT ?,h.account_id FROM account_hs h JOIN accounts a ON a.id=h.account_id
			WHERE h.instance_id=? AND a.status='active'`, id, source)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n == 0 {
			return auth.Reject(wire.CodeNotAllowed, "来源实例没有可迁移的账号")
		}
		return err
	})
	return id, err
}

func (s *Service) runMigrationBatches() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			_ = s.processMigrationBatch(s.ctx)
		}
	}
}

func (s *Service) processMigrationBatch(ctx context.Context) error {
	var batch int64
	var account, source, target, assigned string
	err := s.db.QueryRowContext(ctx, `SELECT b.id,COALESCE(a.account_id,''),b.source_id,b.target_id,COALESCE(h.instance_id,'')
		FROM hs_migration_batches b LEFT JOIN hs_migration_batch_accounts a ON a.batch_id=b.id AND a.outcome IS NULL
		LEFT JOIN account_hs h ON h.account_id=a.account_id AND h.instance_id=b.target_id WHERE b.finished_at IS NULL
		ORDER BY b.id,a.account_id LIMIT 1`).Scan(&batch, &account, &source, &target, &assigned)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if account == "" {
		_, err = s.db.ExecContext(ctx, "UPDATE hs_migration_batches SET finished_at=? WHERE id=?", s.clock.Now().Unix(), batch)
		return err
	}
	var moved bool
	if assigned == target {
		moved, err = true, s.ensureMigrationPolicy(ctx, source)
	} else {
		moved, err = s.Migrate(ctx, account, source, target)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	outcome := "moved"
	if !moved {
		outcome = "failed"
	} else if err != nil {
		outcome = "partial"
	}
	_, err = s.db.ExecContext(ctx, "UPDATE hs_migration_batch_accounts SET outcome=? WHERE batch_id=? AND account_id=?", outcome, batch, account)
	return err
}
