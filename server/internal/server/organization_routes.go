package server

import (
	"net/http"

	"quietdesk/account/wire"
)

func (s *Services) mountOrganizations(mux *http.ServeMux) {
	mux.Handle("POST "+wire.APIPrefix+wire.ManagedHostAccessPath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.HostAccess)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationListPath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.List)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationRoutePath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.Route)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationWritePath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.Write)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationGrantIssuePath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.IssueGrant)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationGrantCheckPath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.CheckGrant)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationGrantEndPath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.ReportGrantEnd)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationGrantRevokePath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.RevokeGrant)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationPolicyReadPath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.ReadPolicy)))
	mux.Handle("POST "+wire.APIPrefix+wire.OrganizationPolicyWritePath, s.Guard.Device(deviceJSONHandler(s, s.Organizations.WritePolicy)))
}
