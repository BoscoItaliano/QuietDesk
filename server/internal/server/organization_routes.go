package server

import (
	"net/http"

	"quietdesk/account/wire"
)

func (s *Services) mountOrganizations(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationListPath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.List)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationWritePath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.Write)))
}
