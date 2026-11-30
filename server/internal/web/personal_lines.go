package web

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/lines"
)

type personalLineItem struct {
	lines.PersonalLine
	Expiring bool
	Expired  bool
}

type personalLinesPage struct {
	Items     []personalLineItem
	CanCreate bool
	Form      *lines.PersonalLine
}

func (w *Web) myPersonalLines(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	if request.Method == http.MethodPost {
		actor := auth.Actor{AccountID: session.Account.ID, IP: w.ClientIP(request)}
		var err error
		id := collected(request, "id")
		switch request.PostForm.Get("action") {
		case "save":
			var input lines.PersonalInput
			input, err = personalLineInput(request, id)
			if err == nil {
				err = w.Lines.PutPersonal(ctx, actor, input)
			}
		case "enable":
			err = w.Lines.SetPersonalEnabled(ctx, actor, id, true)
		case "disable":
			err = w.Lines.SetPersonalEnabled(ctx, actor, id, false)
		case "delete":
			err = w.Lines.DeletePersonal(ctx, actor, id)
		default:
			err = badInput("请选择个人线路操作")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		http.Redirect(response, request, "/me/lines", http.StatusSeeOther)
		return
	}

	list, err := w.Lines.ListPersonal(ctx, session.Account.ID)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	form, err := personalLineForm(request.URL.Query(), list)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	now := w.Clock.Now()
	data := personalLinesPage{CanCreate: list.CanCreate, Form: form}
	for _, line := range list.Lines {
		entry := personalLineItem{PersonalLine: line}
		if line.CredentialExpiresAt != nil {
			expiry := *line.CredentialExpiresAt
			entry.Expired = expiry <= now.Unix()
			entry.Expiring = !entry.Expired && expiry <= now.Add(7*24*time.Hour).Unix()
		}
		data.Items = append(data.Items, entry)
	}
	w.render(response, request, http.StatusOK, Page{Title: "个人线路", View: "personal-lines", Session: session, Data: data})
}

func personalLineForm(query url.Values, list lines.PersonalListing) (*lines.PersonalLine, error) {
	edit, kind, enrollment := query.Get("edit"), query.Get("kind"), query.Get("enrollment")
	if edit == "" && kind == "" {
		return nil, nil
	}
	form := lines.PersonalLine{Kind: "headscale", Enrollment: "interactive"}
	if edit != "" {
		for _, line := range list.Lines {
			if line.ID == edit {
				form = line
				break
			}
		}
		if form.ID == "" {
			return nil, sql.ErrNoRows
		}
	} else if !list.CanCreate {
		return nil, auth.Reject(wire.CodeNotAllowed, "当前账号暂时无法新增个人线路")
	}
	switch kind {
	case "":
	case "headscale", "tailscale":
		form.Kind = kind
	default:
		return nil, badInput("请选择有效的线路类型")
	}
	switch enrollment {
	case "":
	case "managed", "shared_key", "interactive":
		form.Enrollment = enrollment
	default:
		return nil, badInput("请选择有效的接入方式")
	}
	return &form, nil
}

func personalLineInput(request *http.Request, id string) (lines.PersonalInput, error) {
	input := lines.PersonalInput{
		ID: id, Kind: collected(request, "kind"), Name: collected(request, "name"),
		ControlURL: collected(request, "controlURL"), Enrollment: collected(request, "enrollment"),
		SharedKey: request.PostForm.Get("sharedKey"), APIKey: request.PostForm.Get("apiKey"),
		User: collected(request, "user"), ClientID: collected(request, "clientID"),
		ClientSecret: request.PostForm.Get("clientSecret"), Tags: strings.Fields(request.PostForm.Get("tags")),
		ManagedConsent: request.PostForm.Get("managedConsent") == "yes",
	}
	if raw := collected(request, "credentialExpiresAt"); raw != "" {
		expiry, err := time.Parse("2006-01-02T15:04", raw)
		if err != nil {
			return input, badInput("请输入有效的共享密钥到期时间（UTC）")
		}
		value := expiry.Unix()
		input.CredentialExpiresAt = &value
	}
	return input, nil
}
