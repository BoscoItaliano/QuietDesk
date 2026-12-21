package web

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"quietdesk/account/wire"
	protocol "quietdesk/relay"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/relay"
	"quietdesk/server/internal/store"
)

type relayRow struct {
	relay.Node
	State, Command, ProbeRepairCommand string
	CheckCurrentKey                    bool
	BeatFresh                          bool
	Usage                              relay.DailyUsage
	Version, VersionSource             string
	VersionAt                          int64
	NewerVersion                       string
	DispatchVersion                    string
}

func (r relayRow) ProxyStatus() string {
	switch {
	case !r.UsageConfigured:
		return "需要先配置用量密钥和 HTTPS 心跳"
	case !r.Enabled:
		return "节点已停用"
	case !r.BeatFresh:
		return "等待心跳确认。无法直连管理端时，请在宿主机执行迁移命令"
	case r.Beat.ProxyRoute == "":
		return "当前程序未报告代理能力，请先更新中继程序"
	case r.Beat.ProxyIssue == "storage":
		return "无法保存代理配置，请检查更新目录权限"
	case r.Beat.ProxyIssue == "invalid":
		return "节点拒绝了无效的代理地址"
	case r.ManagementProxy != nil && protocol.ProxyRouteID(*r.ManagementProxy) != r.Beat.ProxyRoute:
		if r.Beat.ProxyIssue == "unreachable" {
			return "新线路试连失败，节点仍使用原线路，下次心跳会重试"
		}
		return "已保存，等待节点试连并确认"
	case r.Beat.ProxyRoute == "direct":
		return "节点已确认直连"
	default:
		return "节点已确认使用代理"
	}
}

type relayPage struct {
	Rows                []relayRow
	Form                relay.Node
	Super, Editing      bool
	KeyFile, CurrentKey string
	UsageKey, UsageNode string
	LogNode             string
	ProxyNode           string
	Catalog             *relay.UpdateCatalogStatus
	PlatformRelayList   bool
	ClientRouteSwitch   bool
}

func (w *Web) relayRows(ctx context.Context, currentKey string, super bool) ([]relayRow, error) {
	nodes, err := w.Relay.List(ctx)
	if err != nil {
		return nil, err
	}
	now := w.Clock.Now()
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		return nil, err
	}
	origin := settings.Origin(w.PublicURL)
	rows := make([]relayRow, 0, len(nodes))
	for _, node := range nodes {
		endpoint, _ := url.Parse(node.Address)
		usage, err := w.Relay.NodeUsage(ctx, node.ID, protocol.UsageDay(now))
		if err != nil {
			return nil, err
		}
		command := fmt.Sprintf("quietdesk-relay --listen :%s --cert /path/relay.crt --key /path/relay.key --ticket-key-file /path/ticket-keys.txt --ticket-issuer %s --node-id %s",
			endpoint.Port(), w.Relay.ServerID, node.ID)
		if node.UsageConfigured && strings.HasPrefix(origin, "https://") {
			urlArgument := "'" + strings.ReplaceAll(origin+protocol.UsagePath, "'", "'\\''") + "'"
			command += " --usage-url " + urlArgument + " --usage-key-file /path/usage-key.txt --update-dir /var/lib/quietdesk-relay/updates"
		}
		if super && node.UsageConfigured && strings.HasPrefix(origin, "https://") && node.ManagementProxy != nil {
			command += " --management-proxy " + quoteNodeArg(proxyArgument(node.ManagementProxy))
		}
		row := relayRow{Node: node, State: node.State(now), BeatFresh: node.Beat.Fresh(now), CheckCurrentKey: node.Enabled && currentKey != "" && node.Health.SignerKID != currentKey,
			Command: command, Usage: usage, Version: node.Health.Version, VersionSource: "TLS 探测", VersionAt: node.Health.CheckedAt}
		if _, ok := nodeEnrollmentInput("relay", node.ID, node.Name, node.Address); super && ok && wire.ValidServerURL(origin, false) && node.CertSHA256 != nil {
			if port, _ := strconv.Atoi(endpoint.Port()); port < 65535 {
				row.ProbeRepairCommand = repairProbeCommand(origin, node.ID, node.Address, node.ManagementProxy)
			}
		}
		if node.Beat.RelayVersion != "" && (row.Version == "" || node.Beat.At >= row.VersionAt) {
			row.Version, row.VersionSource, row.VersionAt = node.Beat.RelayVersion, "节点心跳", node.Beat.At
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (w *Web) relays(response http.ResponseWriter, request *http.Request, session *Session) {
	ctx := request.Context()
	page := Page{Title: "平台中继", View: "relays", Session: session}
	data := relayPage{Super: session.Account.Role == "superadmin", Form: relay.Node{Enabled: true}}
	if request.Method == http.MethodPost {
		id, action := collected(request, "id"), request.PostForm.Get("action")
		ctx = audit.WithOperator(ctx, session.Account.ID, w.ClientIP(request))
		if action != "refresh-release" && action != "route-switch-policy" && action != "relay-list-policy" && !wire.ValidRelayNodeID(id) {
			w.fail(response, request, session, badInput("请输入有效的中继节点标识"))
			return
		}
		var err error
		shouldCheck := false
		switch action {
		case "route-switch-policy", "relay-list-policy":
			list := action == "relay-list-policy"
			audit := "relay.route-switch"
			problem := "请选择是否允许切换线路"
			page.Message = "已更新同账号远控的线路切换策略。"
			if list {
				audit = "relay.node-list"
				problem = "请选择是否向用户显示平台中继节点"
				page.Message = "已更新平台中继节点的用户可见性。"
			}
			value := request.PostForm.Get("enabled")
			if value != "1" && value != "0" {
				w.fail(response, request, session, badInput(problem))
				return
			}
			err = store.Transaction(ctx, w.DB, func(tx *sql.Tx) error {
				var changed bool
				if err := config.UpdateTx(ctx, tx, func(settings *config.Settings) error {
					target := &settings.ClientRouteSwitch
					if list {
						target = &settings.PlatformRelayList
					}
					changed = *target != (value == "1")
					*target = value == "1"
					return nil
				}); err != nil || !changed {
					return err
				}
				if err := w.publishAccountPolicyChange(ctx, tx); err != nil {
					return err
				}
				return w.record(ctx, tx, session, request, audit, value)
			})

		case "refresh-release":
			if w.Relay.Updates == nil {
				page.Problem = "管理端尚未配置中继程序更新源。"
			} else {
				w.Relay.Updates.RequestRefresh()
				page.Message = "已请求管理端检查发行版本并同步程序。"
				err = w.record(ctx, w.DB, session, request, "relay.update.check", "")
			}
		case "send-update", "cancel-update":
			cancel := action == "cancel-update"
			err = w.Relay.SetManualUpdate(ctx, id, collected(request, "version"), cancel)
			if errors.Is(err, relay.ErrManualUpdateUnavailable) {
				err = badInput("节点或可下发版本已变化，请刷新页面并确认节点已启用托管更新")
			}
			data.LogNode = id
			if cancel {
				page.Message = "已撤销本次手动下发，自动下发设置保持不变。"
			} else {
				page.Message = "已安排手动下发。节点在下次心跳时获取指定版本，空闲后安装；进度见该节点的更新日志。"
			}
		case "enable-auto-update", "disable-auto-update":
			enable := action == "enable-auto-update"
			data.LogNode = id
			err = w.Relay.SetAutoUpdate(ctx, id, enable)
			if enable {
				if err == nil && w.Relay.Updates != nil {
					w.Relay.Updates.RequestRefresh()
				}
				page.Message = "已开启该节点的自动下发。支持托管更新的节点会在心跳时检查可用版本。"
			} else {
				page.Message = "已暂停向该节点下发新的更新。"
			}
		case "management-proxy":
			if len(request.PostForm["managementProxy"]) != 1 {
				err = badInput("请输入代理地址，或清空地址改为直连")
				break
			}
			err = w.Relay.SetManagementProxy(ctx, id, collected(request, "managementProxy"))
			if errors.Is(err, protocol.ErrManagementProxy) {
				err = badInput("请填写带端口的 HTTP、HTTPS 或 SOCKS5 地址。不能包含账号、密码、路径或参数。")
			}
			data.ProxyNode = id
			page.Message = "已保存此节点的出站设置。请查看节点心跳确认结果。"
		case "save":
			node := relay.Node{ID: id, Name: collected(request, "name"), Address: collected(request, "address"), Region: collected(request, "region"), Enabled: request.PostForm.Has("enabled")}
			if pin := collected(request, "certSHA256"); pin != "" {
				node.CertSHA256 = &pin
			}
			var saved relay.Node
			saved, data.UsageKey, err = w.Relay.Register(ctx, node)
			data.UsageNode = id
			shouldCheck = err == nil && saved.Enabled
		case "provision-usage":
			data.UsageKey, err = w.Relay.ProvisionUsage(ctx, id)
			data.UsageNode = id
		case "enable", "disable":
			err = w.Relay.SetEnabled(ctx, id, action == "enable")
			shouldCheck = err == nil && action == "enable"
		case "delete":
			err = w.Relay.Delete(ctx, id)
		case "check":
			shouldCheck = true
		default:
			err = badInput("请选择中继操作")
		}
		if errors.Is(err, relay.ErrInvalidNode) {
			err = badInput("请检查节点名称、TLS 地址及 SHA‑256 证书指纹")
		}
		if errors.Is(err, relay.ErrUsageKeyConfigured) {
			err = badInput("中继不存在或已配置用量密钥")
		}
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		if shouldCheck {
			health, probeErr := w.Relay.Check(ctx, id)
			if action == "check" {
				if health.CheckedAt == 0 && probeErr != nil {
					w.fail(response, request, session, probeErr)
					return
				}
				if err := w.record(ctx, w.DB, session, request, "relay.check", id); err != nil {
					page.Problem = "已执行探测，审计写入失败。"
				} else if probeErr == nil && health.Version != "" {
					page.Message = "节点探测完成，运行版本为 " + health.Version + "。"
				}
			}
			if probeErr != nil && page.Problem == "" {
				page.Problem = "探测未通过，请查看节点状态。"
			}
		}
		if page.Problem == "" && page.Message == "" {
			page.Message = "中继操作已完成"
		}
	}
	settings, err := config.Read(ctx, w.DB)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	data.PlatformRelayList = settings.PlatformRelayList
	data.ClientRouteSwitch = settings.ClientRouteSwitch
	keys, err := w.Relay.TicketKeys(ctx)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	if len(keys) > 0 {
		data.CurrentKey = keys[0].KID
		var content strings.Builder
		for _, key := range keys {
			fmt.Fprintf(&content, "%s %s\n", key.KID, key.Pub)
		}
		data.KeyFile = content.String()
	}
	data.Rows, err = w.relayRows(ctx, data.CurrentKey, data.Super)
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	if w.Relay.Updates != nil {
		catalog := w.Relay.Updates.Snapshot()
		data.Catalog = &catalog
		for i := range data.Rows {
			row := &data.Rows[i]
			if protocol.IsNewerRelayVersion(catalog.Version, row.Version) {
				row.NewerVersion = catalog.Version
			}
			if row.Enabled && row.UsageConfigured && row.Beat.ManagedUpdate && !row.Beat.Draining &&
				(row.Beat.Platform == "linux-arm64" || row.Beat.Platform == "linux-amd64") &&
				protocol.IsNewerRelayVersion(catalog.Version, row.Beat.RelayVersion) && row.ManualUpdateVersion != catalog.Version {
				row.DispatchVersion = catalog.Version
			}
		}
	}
	if editing := request.URL.Query().Get("id"); data.Super && editing != "" && request.Method == http.MethodGet {
		data.Form, err = w.Relay.Get(ctx, editing)
		if err != nil {
			w.fail(response, request, session, err)
			return
		}
		data.Editing = true
	}
	page.Data = data
	w.render(response, request, http.StatusOK, page)
}

// relayUpdateLog feeds the node's live update log on the relay page.
func (w *Web) relayUpdateLog(response http.ResponseWriter, request *http.Request, _ *Session) {
	id := request.PathValue("id")
	if !wire.ValidRelayNodeID(id) {
		http.NotFound(response, request)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	httpx.JSON(response, http.StatusOK, map[string]any{"events": w.Relay.Log.Events(id)})
}

func (w *Web) relayPackage(response http.ResponseWriter, request *http.Request, session *Session) {
	arch, artifact := request.PathValue("arch"), request.PathValue("artifact")
	if (arch != "amd64" && arch != "arm64") || (artifact != "program" && artifact != "image") {
		http.NotFound(response, request)
		return
	}
	if w.Relay.Updates == nil {
		w.errorPage(response, request, session, http.StatusServiceUnavailable, "管理端尚未配置中继程序更新源")
		return
	}
	open := w.Relay.Updates.OpenBootstrap
	if artifact == "image" {
		open = w.Relay.Updates.OpenBootstrapImage
	}
	file, size, metadata, err := open(arch)
	if err != nil {
		w.errorPage(response, request, session, http.StatusServiceUnavailable, "暂无可下载的已验证中继程序，请先同步发布版本")
		return
	}
	defer file.Close()
	name := fmt.Sprintf("quietdesk-relay-%s-linux-%s", metadata, arch)
	if artifact == "image" {
		name = protocol.RelayImageName(arch)
		response.Header().Set("X-QuietDesk-SHA256", metadata)
	}
	response.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	serveCachedRelayFile(response, file, size)
}

func serveCachedRelayFile(response http.ResponseWriter, file io.Reader, size int64) {
	_ = http.NewResponseController(response).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	response.Header().Set("Content-Type", "application/octet-stream")
	response.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(response, file)
}
