package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

func (s *Services) mountAddressBook(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+wire.AddressBookPullPath, s.Guard.Device(addressBookHandler(s, s.Devices.PullAddressBook)))
	mux.Handle("POST "+wire.APIPrefix+wire.AddressBookWritePath, s.Guard.Device(addressBookHandler(s, s.Devices.WriteAddressBook)))
}

func addressBookHandler[Request, Reply any](s *Services, handle func(context.Context, auth.Actor, Request) (Reply, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx := r.Context()
		body := bytes.TrimSpace(auth.RequestBody(ctx))
		var request Request
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		if len(body) == 0 || body[0] != '{' || d.Decode(&request) != nil || d.Decode(new(json.RawMessage)) != io.EOF {
			s.reply(w, 0, nil, badRequest())
			return
		}
		actor, _ := auth.DeviceActor(ctx)
		result, err := handle(ctx, actor, request)
		s.reply(w, http.StatusOK, result, err)
	}
}
