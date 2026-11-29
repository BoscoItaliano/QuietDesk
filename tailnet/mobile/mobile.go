// In-process embedded Tailscale / Headscale C ABI library for QuietDesk iOS (`c-archive`)
// and Android (`c-shared`), reusing `quietdesk/tailnet/internal/node` without system VPN entitlements.
package main

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"quietdesk/tailnet/internal/node"

	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
	"tailscale.com/util/dnsname"
)

type StartConfig struct {
	StateDir     string `json:"stateDir"`
	ControlURL   string `json:"controlURL"`
	Hostname     string `json:"hostname"`
	ListenPort   uint16 `json:"listenPort"`
	AllowTestEnv bool   `json:"allowTestEnv,omitempty"`
}

type StartResult struct {
	OK         bool   `json:"ok"`
	Handle     uint64 `json:"handle,omitempty"`
	ControlURL string `json:"controlURL,omitempty"`
	Error      string `json:"error,omitempty"`
}

type mobileNode struct {
	controlURL string
	server     *tsnet.Server
	helper     *node.Helper
}

var (
	runtimeOnce sync.Once
	registryMu  sync.Mutex
	registry    = make(map[uint64]*mobileNode)
	nextHandle  atomic.Uint64
)

func initMobileRuntime(allowTestEnv bool) {
	runtimeOnce.Do(func() {
		log.SetOutput(io.Discard)
		// Bound userspace WireGuard + netstack Go heap on iOS/Android mobile devices.
		debug.SetMemoryLimit(64 << 20)
		if !allowTestEnv {
			for _, env := range os.Environ() {
				key, _, _ := strings.Cut(env, "=")
				if strings.HasPrefix(key, "TS_") || strings.HasPrefix(key, "TSNET_") {
					_ = os.Unsetenv(key)
				}
			}
		}
	})
}

func StartJSON(cfgJSON string) string {
	var cfg StartConfig
	if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
		out, _ := json.Marshal(StartResult{OK: false, Error: "启动配置格式无效"})
		return string(out)
	}
	stateDir := strings.TrimSpace(cfg.StateDir)
	if stateDir == "" {
		out, _ := json.Marshal(StartResult{OK: false, Error: "缺少节点状态目录"})
		return string(out)
	}
	control, err := node.NormalizedControlURL(cfg.ControlURL)
	if err != nil {
		out, _ := json.Marshal(StartResult{OK: false, Error: "自建控制服务器需为有效的 HTTPS 地址（不含账号密码或查询参数）"})
		return string(out)
	}
	initMobileRuntime(cfg.AllowTestEnv)

	if err := os.MkdirAll(stateDir, 0700); err != nil {
		out, _ := json.Marshal(StartResult{OK: false, Error: "无法创建 Tailscale 状态目录"})
		return string(out)
	}
	hostName := strings.TrimSpace(cfg.Hostname)
	if hostName == "" {
		machine, _ := os.Hostname()
		if machine == "" {
			machine = "mobile"
		}
		hostName = "quietdesk-" + machine
	}
	nodeDir, enrollmentURL := node.EnrolledNodeState(stateDir, control)
	srv := &tsnet.Server{
		Dir:        nodeDir,
		Hostname:   dnsname.SanitizeHostname(hostName),
		Logf:       logger.Discard,
		UserLogf:   logger.Discard,
		ControlURL: enrollmentURL,
		Port:       cfg.ListenPort,
	}
	helper := &node.Helper{
		Server:       srv,
		PortStateDir: nodeDir,
	}
	handle := nextHandle.Add(1)
	registryMu.Lock()
	registry[handle] = &mobileNode{
		controlURL: control,
		server:     srv,
		helper:     helper,
	}
	registryMu.Unlock()

	out, _ := json.Marshal(StartResult{
		OK:         true,
		Handle:     handle,
		ControlURL: control,
	})
	return string(out)
}

func RequestJSON(handle uint64, reqJSON string) string {
	registryMu.Lock()
	entry := registry[handle]
	registryMu.Unlock()
	if entry == nil {
		out, _ := json.Marshal(node.Response{Error: "Tailscale 节点尚未启动"})
		return string(out)
	}

	var req node.Request
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		out, _ := json.Marshal(node.Response{Error: "请求格式无效"})
		return string(out)
	}
	if req.ID <= 0 {
		req.ID = 1
	}

	res, err := entry.helper.Handle(req)
	res.ID = req.ID
	if err != nil {
		res.Error = err.Error()
	} else if res.AuthURL != "" {
		validated, authErr := node.ValidAuthURL(res.AuthURL, entry.controlURL)
		if authErr != nil {
			res.AuthURL = ""
			res.Error = authErr.Error()
		} else {
			res.AuthURL = validated
		}
	}
	out, _ := json.Marshal(res)
	return string(out)
}

func StopNode(handle uint64) {
	registryMu.Lock()
	entry := registry[handle]
	delete(registry, handle)
	empty := len(registry) == 0
	registryMu.Unlock()
	if entry == nil {
		return
	}
	entry.helper.CloseRoutes()
	_ = entry.server.Close()
	if empty {
		runtime.GC()
		debug.FreeOSMemory()
	}
}

//export qd_tailnet_start
func qd_tailnet_start(cfgJSON *C.char) *C.char {
	if cfgJSON == nil {
		return C.CString(`{"ok":false,"error":"空配置"}`)
	}
	return C.CString(StartJSON(C.GoString(cfgJSON)))
}

//export qd_tailnet_request
func qd_tailnet_request(handle C.uint64_t, reqJSON *C.char) *C.char {
	if reqJSON == nil {
		return C.CString(`{"error":"空请求"}`)
	}
	return C.CString(RequestJSON(uint64(handle), C.GoString(reqJSON)))
}

//export qd_tailnet_stop
func qd_tailnet_stop(handle C.uint64_t) {
	StopNode(uint64(handle))
}

//export qd_tailnet_free_string
func qd_tailnet_free_string(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}

func main() {}
