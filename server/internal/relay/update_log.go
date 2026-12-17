package relay

import (
	"fmt"
	"sync"
	"time"

	protocol "quietdesk/relay"
)

const updateLogLimit = 200

type UpdateEvent struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
}

// UpdateLog keeps the recent update exchanges of each node in memory for the admin console.
// The empty node holds events of the release cache, which concern every node.
type UpdateLog struct {
	mu     sync.Mutex
	events map[string][]UpdateEvent
	last   map[string]string
}

func NewUpdateLog() *UpdateLog {
	return &UpdateLog{events: make(map[string][]UpdateEvent), last: make(map[string]string)}
}

func (l *UpdateLog) Add(node, text string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	rows := append(l.events[node], UpdateEvent{At: time.Now().Unix(), Text: text})
	if len(rows) > updateLogLimit {
		rows = rows[len(rows)-updateLogLimit:]
	}
	l.events[node] = rows
}

// state records a repeating report only when it differs from the node's previous one.
func (l *UpdateLog) state(node, text string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	same := l.last[node] == text
	l.last[node] = text
	l.mu.Unlock()
	if !same {
		l.Add(node, text)
	}
}

func (l *UpdateLog) Forget(node string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.events, node)
	delete(l.last, node)
}

// Events merges the node's events with those of the release cache, oldest first.
func (l *UpdateLog) Events(node string) []UpdateEvent {
	rows := []UpdateEvent{}
	if l == nil {
		return rows
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	own, shared := l.events[node], l.events[""]
	for len(own) != 0 || len(shared) != 0 {
		if len(shared) == 0 || len(own) != 0 && own[0].At <= shared[0].At {
			rows, own = append(rows, own[0]), own[1:]
		} else {
			rows, shared = append(rows, shared[0]), shared[1:]
		}
	}
	return rows
}

func beatSummary(beat Beat) string {
	version := beat.RelayVersion
	if version == "" {
		version = "未知"
	}
	text := "节点心跳：运行版本 " + version
	if beat.Platform != "" {
		text += " · " + beat.Platform
	}
	switch beat.UpdateStatus {
	case "downloading":
		text += " · 正在从管理端下载"
	case "waiting_idle":
		text += fmt.Sprintf(" · 已下载，等待现有连接结束（传输 %d，待接通 %d）", beat.Tunnels, beat.PendingTunnels)
	case "download_failed":
		text += " · 下载失败，5 分钟后重试"
	case "invalid_update":
		text += " · 更新清单校验失败"
	case "rolled_back":
		text += " · 新程序启动失败，已回退"
	case "ready":
		text += " · 更新器就绪"
	}
	if beat.UpdateDetail != "" {
		text += "（" + beat.UpdateDetail + "）"
	}
	return text
}

// decision explains what the heartbeat reply carried, in the order the offer itself is refused.
func (c *UpdateCatalog) decision(beat Beat, enabled, automatic bool, target string, offered bool) string {
	if c == nil {
		return "未下发：管理端没有配置中继程序更新源"
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	version := c.release.Version
	arch, linux := cutLinux(beat.Platform)
	_, built := c.release.Artifacts[arch]
	switch {
	case offered && automatic:
		return "已在心跳回复中下发 " + version + " 的签名清单（自动下发）"
	case offered:
		return "已在心跳回复中下发 " + version + " 的签名清单（手动下发）"
	case !enabled:
		return "未下发：节点已停用"
	case !automatic && target == "":
		return "未下发：自动下发已暂停，也没有手动下发"
	case len(c.envelope) == 0 && c.status.Error != "":
		return "未下发：管理端没有已校验的发行版本，最近检查失败：" + c.status.Error
	case len(c.envelope) == 0:
		return "未下发：管理端还没有缓存已校验的发行版本"
	case !beat.ManagedUpdate:
		return "未下发：节点没有启用托管更新，请检查启动参数 --update-dir 和用量上报"
	case !linux || !built:
		return "未下发：可下发版本 " + version + " 没有适用于 " + beat.Platform + " 的程序"
	case beat.Draining:
		return "未下发：节点正在下线"
	case !protocol.IsNewerRelayVersion(version, beat.RelayVersion):
		return "未下发：可下发版本 " + version + " 不高于节点运行版本"
	case !automatic && target != version:
		return "未下发：手动下发的 " + target + " 与当前可下发版本 " + version + " 不一致，请重新选择"
	}
	return "未下发"
}
