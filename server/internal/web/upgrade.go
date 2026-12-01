package web

import (
	"net/http"
	"strings"

	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/updater"
)

type upgradePageData struct {
	Snapshot       updater.Snapshot
	ManualCommand  string
	PlatformsLabel string
}

func (w *Web) upgradeSnapshot(r *http.Request, forceRefresh bool) updater.Snapshot {
	if w.Updater == nil {
		return updater.Snapshot{
			Repository: updater.DefaultImageRepo,
			Tag:        updater.DefaultImageTag,
		}
	}
	return w.Updater.Inspect(r.Context(), forceRefresh)
}

func (w *Web) upgradePage(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	message := ""
	problem := ""
	forceRefresh := false

	if request.URL.Query().Get("upgraded") == "1" {
		message = "系统软升级已完成，当前运行实例已通过健康检查。"
	}

	if request.Method == http.MethodPost {
		action := collected(request, "action")
		switch action {
		case "check":
			forceRefresh = true
			snap := w.upgradeSnapshot(request, true)
			switch {
			case snap.CheckError != "":
				problem = "检查远端镜像失败：" + snap.CheckError
			case snap.NotPublished:
				message = "已连接镜像仓库，远端尚未发布 " + snap.Repository + ":" + snap.Tag + " 镜像。"
			case snap.UpdateAvailable:
				label := snap.Remote.Digest[:min(19, len(snap.Remote.Digest))]
				if snap.Remote.Version != "" {
					label = "v" + strings.TrimPrefix(snap.Remote.Version, "v")
				}
				message = "检测到 GitHub 新版本镜像：" + label + "，可立即执行软升级。"
			default:
				message = "已完成检查，当前运行版本已是最新镜像。"
			}
			w.renderUpgrade(response, request, session, snap, message, problem)
			return

		case "apply":
			if w.Updater == nil {
				w.errorPage(response, request, session, http.StatusServiceUnavailable, "当前未启用升级管理器")
				return
			}
			before := w.Updater.Inspect(ctx, false)
			expectedDigest := collected(request, "digest")
			req, err := w.Updater.Trigger(session.Account.Username, expectedDigest)
			if err != nil {
				snap := w.Updater.Inspect(ctx, false)
				w.renderUpgrade(response, request, session, snap, "", err.Error())
				return
			}
			_ = w.audit.Write(ctx, w.DB, audit.Entry{
				ActorKind: "admin",
				ActorID:   session.Account.ID,
				Action:    "admin.system.upgrade",
				Target:    req.ImageRepo + "@" + req.Digest,
				IP:        w.ClientIP(request),
				Detail: map[string]any{
					"requestId":   req.ID,
					"fromVersion": before.LocalVersion,
					"toVersion":   req.TargetVersion,
					"tag":         req.Tag,
				},
			})
			snap := w.Updater.Inspect(ctx, false)
			w.renderUpgrade(response, request, session, snap, "已下发软升级指令，正在拉取镜像并平滑重建容器，请勿关闭页面…", "")
			return

		default:
			w.fail(response, request, session, badInput("不支持的升级操作"))
			return
		}
	}

	snap := w.upgradeSnapshot(request, forceRefresh)
	w.renderUpgrade(response, request, session, snap, message, problem)
}

func (w *Web) renderUpgrade(response http.ResponseWriter, request *http.Request, session *Session, snap updater.Snapshot, message, problem string) {
	platformsLabel := "linux/amd64, linux/arm64"
	if len(snap.Remote.Platforms) > 0 {
		platformsLabel = strings.Join(snap.Remote.Platforms, ", ")
	}
	data := upgradePageData{
		Snapshot:       snap,
		ManualCommand:  "./server/deploy/deploy.sh --pull /path/to/fullchain.pem /path/to/privkey.pem",
		PlatformsLabel: platformsLabel,
	}
	w.render(response, request, http.StatusOK, Page{
		Title:   "系统升级",
		View:    "upgrade",
		Session: session,
		Message: message,
		Problem: problem,
		Data:    data,
	})
}

func (w *Web) upgradeStatus(response http.ResponseWriter, request *http.Request, _ *Session) {
	snap := w.upgradeSnapshot(request, false)
	httpx.JSON(response, http.StatusOK, snap)
}
