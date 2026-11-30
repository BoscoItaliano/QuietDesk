package web

import (
	"net/http"
	"strconv"
)

func (w *Web) changeMigration(request *http.Request, action string) (string, bool, error) {
	ctx := request.Context()
	if action == "rollback" {
		account := collected(request, "account")
		changed, err := w.Lines.Rollback(ctx, account)
		return account, changed, err
	}
	source, target := collected(request, "source"), collected(request, "target")
	if action == "migrate-batch" {
		batch, err := w.Lines.QueueMigrationBatch(ctx, source, target)
		return strconv.FormatInt(batch, 10), err == nil, err
	}
	account, err := w.Lines.MigrationAccount(ctx, source, collected(request, "username"))
	if err != nil {
		return "", false, err
	}
	changed, err := w.Lines.Migrate(ctx, account, source, target)
	return account, changed, err
}
