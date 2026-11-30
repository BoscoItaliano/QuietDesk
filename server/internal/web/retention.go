package web

import (
	"database/sql"
	"net/http"

	"quietdesk/server/internal/config"
)

func updateRetention(request *http.Request, tx *sql.Tx) error {
	sessions, err := inputNumber(request, "sessionDays", 0, 3650)
	if err != nil {
		return err
	}
	events, err := inputNumber(request, "eventHours", 1, 168)
	if err != nil {
		return err
	}
	tokens, err := inputNumber(request, "tokenHours", 1, 720)
	if err != nil {
		return err
	}
	return config.UpdateTx(request.Context(), tx, func(s *config.Settings) error {
		s.SessionDays, s.EventHours, s.TokenHours = sessions, events, tokens
		return nil
	})
}
