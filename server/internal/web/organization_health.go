package web

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

type healthView struct {
	organizations.MachineHealth
	Path, Back, Collected, Quiet string
}

func (w *Web) organizationHealth(response http.ResponseWriter, request *http.Request, session *Session, org, id string, actor auth.Actor) {
	path := organizationURL(org, "health", "", id)
	action := ""
	export := request.Method == http.MethodGet && request.URL.Query().Get("format") == "csv"
	if export {
		action = "export"
	}
	if request.Method == http.MethodPost {
		action = collected(request, "action")
		if action == "" || action == "export" {
			w.errorPage(response, request, session, http.StatusBadRequest, "请选择健康上报操作")
			return
		}
	}
	status, err := w.Organizations.MachineHealth(request.Context(), actor, org, id, action)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	if request.Method == http.MethodPost {
		http.Redirect(response, request, path, http.StatusSeeOther)
		return
	}
	view := healthView{MachineHealth: status, Path: path, Back: organizationURL(org, "machines", "", "")}
	if status.CollectedAt > 0 {
		view.Collected = time.Unix(status.CollectedAt, 0).UTC().Format(time.RFC3339)
	}
	if status.QuietUntil > 0 {
		view.Quiet = time.Unix(status.QuietUntil, 0).UTC().Format(time.RFC3339)
	}
	if export {
		writeHealthCSV(response, id, view)
		return
	}
	w.render(response, request, http.StatusOK, Page{Title: "设备资产与健康", View: "organizations", Session: session,
		Data: organizationView{View: "health", Health: &view}})
}

func writeHealthCSV(response http.ResponseWriter, id string, view healthView) {
	response.Header().Set("Content-Type", "text/csv; charset=utf-8")
	response.Header().Set("Content-Disposition", `attachment; filename="device-health.csv"`)
	free := ""
	if view.DiskFree != nil {
		free = strconv.Itoa(*view.DiskFree)
	}
	fields := []string{id, strconv.FormatBool(view.Enabled), view.Presence, view.Sample, view.Collected, view.Quiet, free, view.DiskState}
	if i := view.Inventory; i != nil {
		fields = append(fields, i.Platform, i.Architecture, strconv.Itoa(i.LogicalCPUs), i.OSVersion, i.AgentVersion)
	} else {
		fields = append(fields, "", "", "", "", "")
	}
	writer := csv.NewWriter(response)
	_ = writer.WriteAll([][]string{{"machineId", "enabled", "presence", "sample", "collectedAtUTC", "quietUntilUTC",
		"diskFreePercent", "diskState", "platform", "architecture", "logicalCPUs", "osVersion", "agentVersion"}, fields})
}
