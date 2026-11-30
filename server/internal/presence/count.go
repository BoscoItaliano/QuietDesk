package presence

import "context"

func (s *Service) CountOnline(ctx context.Context) (int, error) {
	var count int
	err := s.WithOnline(func(lookup Lookup) error {
		rows, err := s.db.QueryContext(ctx, `SELECT d.account_id,d.uuid,d.presence_epoch FROM devices d
			JOIN accounts a ON a.id=d.account_id WHERE d.status='active' AND a.status='active'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var account, uuid string
			var epoch int64
			if err := rows.Scan(&account, &uuid, &epoch); err != nil {
				return err
			}
			if _, online := lookup(account, uuid, epoch); online {
				count++
			}
		}
		return rows.Err()
	})
	return count, err
}
