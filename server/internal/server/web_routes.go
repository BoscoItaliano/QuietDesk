package server

import (
	"net/http"

	"quietdesk/server/internal/web"
)

func (s *Services) mountWeb(mux *http.ServeMux) {
	web.Mount(mux, web.Dependencies{
		OIDC: s.options.OIDC, Organizations: s.Organizations, DB: s.db, Clock: s.ring.Clock, Logger: s.logger, PublicURL: s.options.PublicURL,
		ClientIP: s.Guard.IP, HTTPS: s.options.Proxy.HTTPS, Accounts: s.Accounts, Devices: s.Devices, Presence: s.Presence, Lines: s.Lines, Mail: s.Mail, Events: s.Events,
		Relay: s.Relay, Sessions: s.Sessions, Abuse: s.Abuse, Updater: s.Updater, PublicLimit: s.publicLimit,
		IssueEnrollment: s.IssueEnrollment, DeviceCodeInfo: s.DeviceCodeInfo, ApproveDeviceCode: s.ApproveDeviceCode,
		DeviceApprovals: s.DeviceApprovals, DecideDeviceApproval: s.DecideDeviceApproval,
	}, s.options.Lifecycle)
}
