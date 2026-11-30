package web

import (
	"net/http"
	"time"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
)

func (w *Web) abuse(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
	if request.Method == http.MethodPost {
		var err error
		id := collected(request, "id")
		reason := collected(request, "reason")
		expires, timeErr := abuseExpiry(collected(request, "expiresAt"))
		if timeErr != nil {
			w.fail(response, request, session, timeErr)
			return
		}
		switch request.PostForm.Get("action") {
		case "ban-device":
			err = w.Abuse.BanDevice(ctx, actor, id)
		case "unban-device":
			err = w.Abuse.UnbanDevice(ctx, actor, id)
		case "ban-account":
			err = w.Abuse.BanAccount(ctx, actor, id, reason, expires)
		case "unban-account":
			err = w.Abuse.UnbanAccount(ctx, actor, id)
		case "block-ip":
			err = w.Abuse.PutIPBlock(ctx, actor, collected(request, "prefix"), expires)
		case "unblock-ip":
			err = w.Abuse.RemoveIPBlock(ctx, actor, id)
		case "block-domain":
			err = w.Abuse.PutDomainBlock(ctx, actor, collected(request, "domain"))
		case "unblock-domain":
			err = w.Abuse.RemoveDomainBlock(ctx, actor, id)
		case "resolve-report":
			err = w.Abuse.ResolveReport(ctx, actor, id, collected(request, "disposition"), reason, expires)
		case "clear-id-suspension":
			err = w.Sessions.ClearSuspension(ctx, w.sessionOperator(request, session), id)
		default:
			err = badInput("请选择滥用处置操作")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, "/admin/abuse", http.StatusSeeOther)
		return
	}
	page, err := w.Abuse.Dashboard(ctx, actor, request.URL.Query().Get("report"))
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "滥用管理", View: "abuse", Data: page, Session: session})
}

func abuseExpiry(raw string) (*int64, error) {
	if raw == "" {
		return nil, nil
	}
	value, err := time.Parse("2006-01-02T15:04", raw)
	if err != nil {
		return nil, badInput("请输入有效的到期时间（UTC）")
	}
	seconds := value.Unix()
	return &seconds, nil
}

func updateAbuseSettings(request *http.Request, settings *config.Settings) error {
	fields := []struct {
		name  string
		value *int
	}{
		{"pow-register", &settings.POWOverrides.Register}, {"pow-login", &settings.POWOverrides.Login},
		{"pow-forgot", &settings.POWOverrides.Forgot}, {"pow-deviceCode", &settings.POWOverrides.DeviceCode},
	}
	for _, field := range fields {
		if collected(request, field.name) == "" {
			*field.value = 0
			continue
		}
		value, err := inputNumber(request, field.name, 8, 26)
		if err != nil {
			return err
		}
		*field.value = value
	}
	reports, err := inputNumber(request, "reportAccount", 1, 100000)
	if err == nil {
		settings.Limits.ReportAccount = reports
	}
	return err
}
