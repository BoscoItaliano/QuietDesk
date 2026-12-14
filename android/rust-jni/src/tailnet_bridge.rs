//! Dynamic C ABI bindings to `tailnet/mobile` (`libquietdesk_tailnet.so` / `.dylib`) and
//! `PortMappingViewer` session manager for Android & macOS interop checks.

use crate::account_viewer::{self, AuthorizedRoute};
use quietdesk_core::account::parse_account_address;
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::pairing::PairingKey;
use quietdesk_core::port_mapping::{
    PortMappingState, PortMappingTarget, PortMappingViewer, PortMappingViewerConfig,
};
use quietdesk_core::relay::{
    self, RelayConnectionStrategy, RelayCredential, RelayEndpoint, RelayPeerAssistMode,
    RelayViewerBridge, RelayViewerConfig,
};
use quietdesk_core::tailnet::{TailnetSource, ordered_sources, parse_tailnet_address};
use serde::Deserialize;
use serde_json::{Value, json};
use std::collections::HashMap;
use std::ffi::{CStr, CString, c_char, c_int, c_void};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, LazyLock, Mutex};
use uuid::Uuid;

unsafe extern "C" {
    fn dlopen(filename: *const c_char, flags: c_int) -> *mut c_void;
    fn dlsym(handle: *mut c_void, symbol: *const c_char) -> *mut c_void;
}

const RTLD_NOW: c_int = 2;

type FnStart = unsafe extern "C" fn(*const c_char) -> *mut c_char;
type FnRequest = unsafe extern "C" fn(u64, *const c_char) -> *mut c_char;
type FnStop = unsafe extern "C" fn(u64);
type FnFree = unsafe extern "C" fn(*mut c_char);

#[derive(Clone, Copy)]
struct TailnetAbi {
    library: usize,
    start: FnStart,
    terminal: Option<FnStart>,
    request: FnRequest,
    stop: FnStop,
    free: FnFree,
}

impl TailnetAbi {
    unsafe fn from_handle(lib: *mut c_void) -> Option<Self> {
        if lib.is_null() {
            return None;
        }
        unsafe {
            let s_start = dlsym(lib, c"qd_tailnet_start".as_ptr());
            let terminal = dlsym(lib, c"qd_terminal_request".as_ptr());
            let s_req = dlsym(lib, c"qd_tailnet_request".as_ptr());
            let s_stop = dlsym(lib, c"qd_tailnet_stop".as_ptr());
            let s_free = dlsym(lib, c"qd_tailnet_free_string".as_ptr());
            if s_start.is_null() || s_req.is_null() || s_stop.is_null() || s_free.is_null() {
                return None;
            }
            Some(Self {
                library: lib as usize,
                start: std::mem::transmute::<*mut c_void, FnStart>(s_start),
                terminal: (!terminal.is_null())
                    .then(|| std::mem::transmute::<*mut c_void, FnStart>(terminal)),
                request: std::mem::transmute::<*mut c_void, FnRequest>(s_req),
                stop: std::mem::transmute::<*mut c_void, FnStop>(s_stop),
                free: std::mem::transmute::<*mut c_void, FnFree>(s_free),
            })
        }
    }

    fn take_string(&self, ptr: *mut c_char) -> String {
        if ptr.is_null() {
            return String::new();
        }
        unsafe {
            let text = CStr::from_ptr(ptr).to_string_lossy().into_owned();
            (self.free)(ptr);
            text
        }
    }

    fn start_json(&self, cfg: &Value) -> Result<Value> {
        let s = cfg.to_string();
        let c = CString::new(s).map_err(|_| DeskError::invalid("Tailscale 配置包含非法空字节"))?;
        let raw = unsafe { self.take_string((self.start)(c.as_ptr())) };
        serde_json::from_str(&raw).map_err(|_| DeskError::invalid("Tailscale 启动响应 JSON 无效"))
    }

    fn request_json(&self, handle: u64, req: &Value) -> Result<Value> {
        let s = req.to_string();
        let c = CString::new(s).map_err(|_| DeskError::invalid("Tailscale 请求包含非法空字节"))?;
        let raw = unsafe { self.take_string((self.request)(handle, c.as_ptr())) };
        serde_json::from_str(&raw).map_err(|_| DeskError::invalid("Tailscale 请求响应 JSON 无效"))
    }

    fn stop_handle(&self, handle: u64) {
        if handle != 0 {
            unsafe { (self.stop)(handle) };
        }
    }
}

#[derive(Default)]
struct TailnetState {
    abi: Option<TailnetAbi>,
    official_handle: u64,
    custom_handle: u64,
    official_state_dir: String,
    custom_state_dir: String,
    custom_control_url: String,
}

static TAILNET: LazyLock<Mutex<TailnetState>> =
    LazyLock::new(|| Mutex::new(TailnetState::default()));
static REQ_SEQ: AtomicU64 = AtomicU64::new(1);

fn ensure_abi_locked(st: &mut TailnetState) -> Result<TailnetAbi> {
    if let Some(abi) = st.abi {
        return Ok(abi);
    }
    for candidate in [c"libquietdesk_tailnet.so", c"libquietdesk_tailnet.dylib"] {
        let lib = unsafe { dlopen(candidate.as_ptr(), RTLD_NOW) };
        if let Some(abi) = unsafe { TailnetAbi::from_handle(lib) } {
            st.abi = Some(abi);
            return Ok(abi);
        }
    }
    Err(DeskError::platform(
        "未找到内置 Tailscale 动态库（libquietdesk_tailnet）",
    ))
}

pub(crate) fn terminal_available() -> bool {
    ensure_abi_locked(&mut TAILNET.lock().unwrap()).is_ok_and(|abi| abi.terminal.is_some())
}

pub(crate) fn terminal_command(mut data: Vec<u8>) -> Option<String> {
    let abi = ensure_abi_locked(&mut TAILNET.lock().unwrap()).ok()?;
    let request = abi.terminal?;
    if data.contains(&0) {
        return None;
    }
    data.push(0);
    let result = unsafe { abi.take_string(request(data.as_ptr().cast())) };
    data.fill(0);
    Some(result)
}

pub(crate) fn mobile_library_handle() -> Result<usize> {
    ensure_abi_locked(&mut TAILNET.lock().unwrap()).map(|abi| abi.library)
}

pub fn load_library_from_path(path: &str) -> Result<()> {
    let c_path = CString::new(path).map_err(|_| DeskError::invalid("动态库路径无效"))?;
    let lib = unsafe { dlopen(c_path.as_ptr(), RTLD_NOW) };
    let Some(abi) = (unsafe { TailnetAbi::from_handle(lib) }) else {
        return Err(DeskError::platform(format!(
            "无法从 {path} 加载 Tailscale C ABI"
        )));
    };
    TAILNET.lock().unwrap().abi = Some(abi);
    Ok(())
}

#[derive(Clone, Debug)]
pub struct OpenedTailnetBridge {
    pub source: TailnetSource,
    pub local_port: u16,
    pub peer_path: Option<String>,
    pub peer_relay: Option<String>,
}

impl OpenedTailnetBridge {
    pub fn state_label(&self) -> String {
        let prefix = match self.source {
            TailnetSource::Official => "tailscale",
            TailnetSource::Custom => "headscale",
        };
        match self.peer_path.as_deref() {
            Some("direct") => format!("{prefix}Direct"),
            Some("derp") => match self.peer_relay.as_deref().filter(|s| !s.is_empty()) {
                Some(region) => format!("{prefix}Derp:{region}"),
                None => format!("{prefix}Derp"),
            },
            _ => prefix.to_string(),
        }
    }
}

fn next_req_id() -> u64 {
    REQ_SEQ.fetch_add(1, Ordering::Relaxed)
}

pub fn open_bridge_for_address(
    address: &str,
    remote_port: u16,
    preferred: Option<TailnetSource>,
) -> Result<OpenedTailnetBridge> {
    let Some((target_ip, explicit_source)) =
        parse_tailnet_address(address).map_err(DeskError::invalid)?
    else {
        return Err(DeskError::invalid(
            "不是有效的 tailscale: 或 headscale: 地址",
        ));
    };
    let pref = explicit_source.or(preferred);

    let (abi, off_h, cus_h) = {
        let mut st = TAILNET.lock().unwrap();
        let abi = ensure_abi_locked(&mut st)?;
        (abi, st.official_handle, st.custom_handle)
    };
    if off_h == 0 && cus_h == 0 {
        return Err(DeskError::Network(
            "内置 Tailscale / Headscale 尚未启用，请先在网络设置中开启并登录".into(),
        ));
    }

    let lookup = |h: u64| -> Option<(bool, Option<String>, Option<String>)> {
        if h == 0 {
            return None;
        }
        let res = abi
            .request_json(
                h,
                &json!({ "id": next_req_id(), "op": "lookup", "host": target_ip }),
            )
            .ok()?;
        if res.get("peerFound").and_then(Value::as_bool) != Some(true) {
            return None;
        }
        let online = res
            .get("peerOnline")
            .and_then(Value::as_bool)
            .unwrap_or(false);
        let path = res
            .get("peerPath")
            .and_then(Value::as_str)
            .map(ToOwned::to_owned);
        let relay = res
            .get("peerRelay")
            .and_then(Value::as_str)
            .map(ToOwned::to_owned);
        Some((online, path, relay))
    };

    let off_look = lookup(off_h);
    let cus_look = lookup(cus_h);
    let mut order = ordered_sources(
        off_look.as_ref().map(|x| x.0),
        cus_look.as_ref().map(|x| x.0),
        pref,
    );
    if order.is_empty() {
        if pref == Some(TailnetSource::Custom) {
            if cus_h != 0 {
                order.push(TailnetSource::Custom);
            }
            if off_h != 0 {
                order.push(TailnetSource::Official);
            }
        } else {
            if off_h != 0 {
                order.push(TailnetSource::Official);
            }
            if cus_h != 0 {
                order.push(TailnetSource::Custom);
            }
        }
    }

    let mut last_err = format!("当前 Tailscale / Headscale 网络中未找到目标设备 {target_ip}");
    for src in order {
        let (h, meta) = match src {
            TailnetSource::Official => (off_h, off_look.as_ref()),
            TailnetSource::Custom => (cus_h, cus_look.as_ref()),
        };
        if h == 0 {
            continue;
        }
        let res = abi.request_json(
            h,
            &json!({
                "id": next_req_id(),
                "op": "open",
                "host": target_ip,
                "port": remote_port,
            }),
        )?;
        let err_str = res.get("error").and_then(Value::as_str).unwrap_or("");
        if let Some(bound) = res
            .get("port")
            .and_then(Value::as_u64)
            .and_then(|p| u16::try_from(p).ok())
            .filter(|&p| p > 0 && err_str.is_empty())
        {
            return Ok(OpenedTailnetBridge {
                source: src,
                local_port: bound,
                peer_path: meta.and_then(|m| m.1.clone()),
                peer_relay: meta.and_then(|m| m.2.clone()),
            });
        }
        if !err_str.is_empty() {
            last_err = err_str.to_string();
        }
    }
    Err(DeskError::Network(last_err))
}

pub fn close_bridge(bridge: &OpenedTailnetBridge) {
    let (abi_opt, h) = {
        let st = TAILNET.lock().unwrap();
        let handle = match bridge.source {
            TailnetSource::Official => st.official_handle,
            TailnetSource::Custom => st.custom_handle,
        };
        (st.abi, handle)
    };
    if let Some(abi) = abi_opt
        && h != 0
    {
        let _ = abi.request_json(
            h,
            &json!({ "id": next_req_id(), "op": "close", "port": bridge.local_port }),
        );
    }
}

#[derive(Deserialize)]
#[serde(tag = "op", rename_all = "camelCase", rename_all_fields = "camelCase")]
enum TailnetCmd {
    SetLibraryPath {
        path: String,
    },
    Configure {
        source: TailnetSource,
        enabled: bool,
        state_dir: Option<String>,
        #[serde(rename = "controlURL")]
        control_url: Option<String>,
        hostname: Option<String>,
        #[serde(default)]
        allow_test_env: bool,
    },
    Login {
        source: TailnetSource,
        state_dir: Option<String>,
        #[serde(rename = "controlURL")]
        control_url: Option<String>,
        hostname: Option<String>,
        auth_key: Option<String>,
        #[serde(default)]
        allow_test_env: bool,
    },
    Logout {
        source: TailnetSource,
    },
    Status {
        source: Option<TailnetSource>,
    },
    Peers {
        source: TailnetSource,
    },
    Share {
        source: TailnetSource,
        port: u16,
        #[serde(default)]
        udp: bool,
    },
    StopAll,
}

fn ensure_node_started(
    source: TailnetSource,
    state_dir: Option<&str>,
    control_url: Option<&str>,
    hostname: Option<&str>,
    allow_test_env: bool,
) -> Result<(TailnetAbi, u64)> {
    let mut st = TAILNET.lock().unwrap();
    let abi = ensure_abi_locked(&mut st)?;
    if let Some(dir) = state_dir.filter(|s| !s.trim().is_empty()) {
        if source == TailnetSource::Official {
            st.official_state_dir = dir.trim().to_string();
        } else {
            st.custom_state_dir = dir.trim().to_string();
        }
    }
    if source == TailnetSource::Custom
        && let Some(ctrl) = control_url
    {
        let trimmed = ctrl.trim();
        if !trimmed.is_empty() && st.custom_control_url != trimmed {
            if st.custom_handle != 0 {
                abi.stop_handle(st.custom_handle);
                st.custom_handle = 0;
            }
            st.custom_control_url = trimmed.to_string();
        }
    }

    let existing = match source {
        TailnetSource::Official => st.official_handle,
        TailnetSource::Custom => st.custom_handle,
    };
    if existing != 0 {
        return Ok((abi, existing));
    }

    let dir = match source {
        TailnetSource::Official => st.official_state_dir.clone(),
        TailnetSource::Custom => {
            if st.custom_state_dir.is_empty() {
                st.official_state_dir.clone()
            } else {
                st.custom_state_dir.clone()
            }
        }
    };
    if dir.is_empty() {
        return Err(DeskError::invalid("缺少 Tailscale 状态目录"));
    }
    let ctrl = if source == TailnetSource::Custom {
        if st.custom_control_url.is_empty() {
            return Err(DeskError::invalid(
                "请填写自建 Headscale 控制服务器 HTTPS 地址",
            ));
        }
        st.custom_control_url.clone()
    } else {
        String::new()
    };

    let host_label = hostname.unwrap_or(match source {
        TailnetSource::Official => "quietdesk-android",
        TailnetSource::Custom => "quietdesk-android-hs",
    });

    let start_res = abi.start_json(&json!({
        "stateDir": dir,
        "controlURL": ctrl,
        "hostname": host_label,
        "allowTestEnv": allow_test_env,
    }))?;
    if start_res.get("ok").and_then(Value::as_bool) != Some(true) {
        let err = start_res
            .get("error")
            .and_then(Value::as_str)
            .unwrap_or("启动 Tailscale 节点失败");
        return Err(DeskError::invalid(err));
    }
    let handle = start_res
        .get("handle")
        .and_then(Value::as_u64)
        .filter(|&h| h > 0)
        .ok_or_else(|| DeskError::invalid("Tailscale 节点句柄无效"))?;
    if let Some(norm) = start_res.get("controlURL").and_then(Value::as_str)
        && source == TailnetSource::Custom
    {
        st.custom_control_url = norm.to_string();
    }
    match source {
        TailnetSource::Official => st.official_handle = handle,
        TailnetSource::Custom => st.custom_handle = handle,
    }
    Ok((abi, handle))
}

fn node_status_value(source: TailnetSource) -> Value {
    let (abi_opt, handle, ctrl) = {
        let st = TAILNET.lock().unwrap();
        let h = match source {
            TailnetSource::Official => st.official_handle,
            TailnetSource::Custom => st.custom_handle,
        };
        (st.abi, h, st.custom_control_url.clone())
    };
    if handle == 0 {
        return json!({
            "enabled": false,
            "state": "Stopped",
            "ip": "",
            "authURL": "",
            "controlURL": if source == TailnetSource::Custom { ctrl } else { String::new() },
        });
    }
    let Some(abi) = abi_opt else {
        return json!({ "enabled": false, "state": "Stopped" });
    };
    match abi.request_json(handle, &json!({ "id": next_req_id(), "op": "status" })) {
        Ok(mut val) => {
            if let Some(map) = val.as_object_mut() {
                map.insert("enabled".into(), Value::Bool(true));
                if source == TailnetSource::Custom {
                    map.insert("controlURL".into(), Value::String(ctrl));
                }
            }
            val
        }
        Err(err) => json!({
            "enabled": true,
            "state": "Error",
            "error": err.to_string(),
        }),
    }
}

pub fn execute_tailnet_command(cmd_json: &str) -> String {
    let cmd: TailnetCmd = match serde_json::from_str(cmd_json) {
        Ok(c) => c,
        Err(err) => {
            return json!({ "ok": false, "error": format!("命令格式无效：{err}") }).to_string();
        }
    };
    match cmd {
        TailnetCmd::SetLibraryPath { path } => match load_library_from_path(&path) {
            Ok(()) => json!({ "ok": true }).to_string(),
            Err(err) => json!({ "ok": false, "error": err.to_string() }).to_string(),
        },
        TailnetCmd::Configure {
            source,
            enabled,
            state_dir,
            control_url,
            hostname,
            allow_test_env,
        } => {
            if !enabled {
                let (abi_opt, old_h) = {
                    let mut st = TAILNET.lock().unwrap();
                    let h = match source {
                        TailnetSource::Official => std::mem::replace(&mut st.official_handle, 0),
                        TailnetSource::Custom => std::mem::replace(&mut st.custom_handle, 0),
                    };
                    (st.abi, h)
                };
                if let Some(abi) = abi_opt {
                    abi.stop_handle(old_h);
                }
                return json!({ "ok": true, "status": node_status_value(source) }).to_string();
            }
            match ensure_node_started(
                source,
                state_dir.as_deref(),
                control_url.as_deref(),
                hostname.as_deref(),
                allow_test_env,
            ) {
                Ok(_) => json!({ "ok": true, "status": node_status_value(source) }).to_string(),
                Err(err) => json!({ "ok": false, "error": err.to_string() }).to_string(),
            }
        }
        TailnetCmd::Login {
            source,
            state_dir,
            control_url,
            hostname,
            auth_key,
            allow_test_env,
        } => {
            let (abi, handle) = match ensure_node_started(
                source,
                state_dir.as_deref(),
                control_url.as_deref(),
                hostname.as_deref(),
                allow_test_env,
            ) {
                Ok(v) => v,
                Err(err) => return json!({ "ok": false, "error": err.to_string() }).to_string(),
            };
            let mut payload = json!({ "id": next_req_id(), "op": "login" });
            if let Some(ak) = auth_key.filter(|s| !s.trim().is_empty()) {
                payload["authKey"] = Value::String(ak);
            }
            match abi.request_json(handle, &payload) {
                Ok(res) => {
                    let err = res.get("error").and_then(Value::as_str).unwrap_or("");
                    if !err.is_empty() {
                        json!({ "ok": false, "error": err }).to_string()
                    } else {
                        json!({ "ok": true, "status": res }).to_string()
                    }
                }
                Err(err) => json!({ "ok": false, "error": err.to_string() }).to_string(),
            }
        }
        TailnetCmd::Logout { source } => {
            let (abi_opt, h) = {
                let st = TAILNET.lock().unwrap();
                let handle = match source {
                    TailnetSource::Official => st.official_handle,
                    TailnetSource::Custom => st.custom_handle,
                };
                (st.abi, handle)
            };
            if let Some(abi) = abi_opt
                && h != 0
            {
                let _ = abi.request_json(h, &json!({ "id": next_req_id(), "op": "logout" }));
            }
            json!({ "ok": true, "status": node_status_value(source) }).to_string()
        }
        TailnetCmd::Status { source } => match source {
            Some(s) => json!({ "ok": true, "status": node_status_value(s) }).to_string(),
            None => json!({
                "ok": true,
                "official": node_status_value(TailnetSource::Official),
                "custom": node_status_value(TailnetSource::Custom),
            })
            .to_string(),
        },
        TailnetCmd::Peers { source } => {
            let (abi_opt, h) = {
                let st = TAILNET.lock().unwrap();
                let handle = match source {
                    TailnetSource::Official => st.official_handle,
                    TailnetSource::Custom => st.custom_handle,
                };
                (st.abi, handle)
            };
            let Some(abi) = abi_opt else {
                return json!({ "ok": true, "peers": [] }).to_string();
            };
            if h == 0 {
                return json!({ "ok": true, "peers": [] }).to_string();
            }
            match abi.request_json(h, &json!({ "id": next_req_id(), "op": "peers" })) {
                Ok(res) => json!({
                    "ok": true,
                    "peers": res.get("peers").cloned().unwrap_or_else(|| json!([])),
                })
                .to_string(),
                Err(err) => json!({ "ok": false, "error": err.to_string() }).to_string(),
            }
        }
        TailnetCmd::Share { source, port, udp } => {
            let (abi_opt, h) = {
                let st = TAILNET.lock().unwrap();
                let handle = match source {
                    TailnetSource::Official => st.official_handle,
                    TailnetSource::Custom => st.custom_handle,
                };
                (st.abi, handle)
            };
            let Some(abi) = abi_opt.filter(|_| h != 0) else {
                return json!({ "ok": false, "error": "Tailscale 节点尚未启动" }).to_string();
            };
            match abi.request_json(
                h,
                &json!({ "id": next_req_id(), "op": "share", "port": port, "udp": udp }),
            ) {
                Ok(res) => {
                    let err = res.get("error").and_then(Value::as_str).unwrap_or("");
                    if !err.is_empty() {
                        json!({ "ok": false, "error": err }).to_string()
                    } else {
                        json!({ "ok": true, "port": res.get("port") }).to_string()
                    }
                }
                Err(err) => json!({ "ok": false, "error": err.to_string() }).to_string(),
            }
        }
        TailnetCmd::StopAll => {
            let (abi_opt, off, cus) = {
                let mut st = TAILNET.lock().unwrap();
                (
                    st.abi,
                    std::mem::replace(&mut st.official_handle, 0),
                    std::mem::replace(&mut st.custom_handle, 0),
                )
            };
            if let Some(abi) = abi_opt {
                abi.stop_handle(off);
                abi.stop_handle(cus);
            }
            json!({ "ok": true }).to_string()
        }
    }
}

// MARK: - Port Mapping Manager (quietdesk-mapping/1)

struct ActivePortMapping {
    target_host: String,
    target_port: u16,
    viewer: PortMappingViewer,
    relay_bridge: Option<Arc<RelayViewerBridge>>,
    tailnet_bridge: Option<OpenedTailnetBridge>,
    account_route: Option<Arc<AuthorizedRoute>>,
    account_watch: Option<tokio::task::JoinHandle<()>>,
}

impl Drop for ActivePortMapping {
    fn drop(&mut self) {
        self.viewer.stop();
        if let Some(watch) = self.account_watch.take() {
            watch.abort();
        }
        if let Some(rb) = &self.relay_bridge {
            rb.stop();
        }
        if let Some(tb) = &self.tailnet_bridge {
            close_bridge(tb);
        }
    }
}

static MAPPINGS: LazyLock<Mutex<HashMap<String, ActivePortMapping>>> =
    LazyLock::new(|| Mutex::new(HashMap::new()));

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct PortMappingStart {
    id: String,
    host: String,
    #[serde(default)]
    port: u16,
    #[serde(default)]
    code: String,
    target_host: String,
    target_port: u16,
    #[serde(default)]
    local_port: u16,
    device_id: Option<String>,
    relay_endpoint: Option<String>,
    relay_access_key: Option<String>,
    relay_device_id: Option<String>,
    relay_strategy: Option<RelayConnectionStrategy>,
    relay_pinned_cert: Option<String>,
    #[serde(rename = "relayCertSHA256")]
    relay_cert_sha256: Option<String>,
}

#[derive(Deserialize)]
#[serde(tag = "op", rename_all = "camelCase", rename_all_fields = "camelCase")]
enum PortMappingCmd {
    Start(Box<PortMappingStart>),
    Status { id: Option<String> },
    Stop { id: String },
    StopAll,
}

fn mapping_entry_json(id: &str, entry: &ActivePortMapping) -> Value {
    let st = entry.viewer.current_state();
    let (state_name, port, connections, reason) = match st {
        PortMappingState::Authorizing => ("authorizing", entry.viewer.bound_local_port(), 0, None),
        PortMappingState::Listening { port, connections } => ("listening", port, connections, None),
        PortMappingState::TargetFailed { port, reason } => (
            "targetFailed",
            port,
            entry.viewer.active_connections(),
            Some(reason),
        ),
        PortMappingState::Failed(reason) => ("failed", 0, 0, Some(reason)),
        PortMappingState::Stopped => ("stopped", 0, 0, None),
    };
    json!({
        "id": id,
        "state": state_name,
        "boundPort": port,
        "connections": connections,
        "targetHost": entry.target_host,
        "targetPort": entry.target_port,
        "reason": reason,
    })
}

pub fn execute_port_mapping_command(runtime: &tokio::runtime::Runtime, cmd_json: &str) -> String {
    let cmd: PortMappingCmd = match serde_json::from_str(cmd_json) {
        Ok(c) => c,
        Err(err) => {
            return json!({ "ok": false, "error": format!("映射命令格式无效：{err}") }).to_string();
        }
    };
    match cmd {
        PortMappingCmd::Start(request) => {
            let PortMappingStart {
                id,
                host,
                port,
                code,
                target_host,
                target_port,
                local_port,
                device_id,
                relay_endpoint,
                relay_access_key,
                relay_device_id,
                relay_strategy,
                relay_pinned_cert,
                relay_cert_sha256,
            } = *request;
            let target = match PortMappingTarget::new(&target_host, target_port) {
                Ok(t) => t,
                Err(err) => return json!({ "ok": false, "error": err.to_string() }).to_string(),
            };
            let dev_uuid = device_id
                .as_deref()
                .and_then(|s| Uuid::parse_str(s.trim()).ok());

            match parse_account_address(&host) {
                Ok(Some(nid)) => {
                    let route = match runtime.block_on(account_viewer::mapping(nid)) {
                        Ok(route) => Arc::new(route),
                        Err(err) => {
                            return json!({ "ok": false, "error": err.to_string() }).to_string();
                        }
                    };
                    let _guard = runtime.enter();
                    let mapping = PortMappingViewerConfig {
                        remote_host: route.endpoint.ip().to_string(),
                        remote_port: route.endpoint.port(),
                        key: route.credential.key.clone(),
                        target: target.clone(),
                        local_port,
                        device_id: dev_uuid,
                        on_state: None,
                    };
                    let viewer = if route.proxied_direct() {
                        PortMappingViewer::start_device(
                            mapping,
                            Some((route.credential.id, route.credential.scope)),
                        )
                    } else {
                        PortMappingViewer::start_trusted(
                            mapping,
                            route.credential.id,
                            route.credential.scope,
                        )
                    };
                    let mut mappings = MAPPINGS.lock().unwrap();
                    let rule_id = id.clone();
                    let watch_route = route.clone();
                    let watch = runtime.spawn(async move {
                        watch_route.invalidated().await;
                        let mut mappings = MAPPINGS.lock().unwrap();
                        if mappings
                            .get(&rule_id)
                            .and_then(|entry| entry.account_route.as_ref())
                            .is_some_and(|owner| Arc::ptr_eq(owner, &watch_route))
                        {
                            mappings.remove(&rule_id);
                        }
                    });
                    let active = ActivePortMapping {
                        target_host: target.host().to_string(),
                        target_port: target.port(),
                        viewer,
                        relay_bridge: None,
                        tailnet_bridge: None,
                        account_route: Some(route),
                        account_watch: Some(watch),
                    };
                    let snapshot = mapping_entry_json(&id, &active);
                    mappings.insert(id, active);
                    return json!({ "ok": true, "mapping": snapshot }).to_string();
                }
                Ok(None) => {}
                Err(err) => return json!({ "ok": false, "error": err.to_string() }).to_string(),
            }
            let Ok(key) = PairingKey::parse(&code) else {
                return json!({ "ok": false, "error": "配对码无效" }).to_string();
            };

            // Stop any prior mapping with the same rule ID before re-creating.
            MAPPINGS.lock().unwrap().remove(&id);

            let strategy = relay_strategy.unwrap_or(RelayConnectionStrategy::Direct);
            let trimmed_host = host.trim().to_string();

            let mut dial_host = trimmed_host.clone();
            let mut dial_port = port;
            let mut relay_bridge: Option<Arc<RelayViewerBridge>> = None;
            let mut tailnet_bridge: Option<OpenedTailnetBridge> = None;

            if quietdesk_core::tailnet::embedded_host(&trimmed_host).is_some() {
                match open_bridge_for_address(&trimmed_host, port, None) {
                    Ok(opened) => {
                        dial_host = "127.0.0.1".into();
                        dial_port = opened.local_port;
                        tailnet_bridge = Some(opened);
                    }
                    Err(err) => {
                        return json!({ "ok": false, "error": err.to_string() }).to_string();
                    }
                }
            } else if strategy == RelayConnectionStrategy::Relay || trimmed_host.is_empty() {
                let Some(ep_str) = relay_endpoint.as_deref().filter(|s| !s.trim().is_empty())
                else {
                    return json!({ "ok": false, "error": "缺少中继节点地址" }).to_string();
                };
                let Ok(ep) = RelayEndpoint::parse(ep_str) else {
                    return json!({ "ok": false, "error": "中继节点地址无效" }).to_string();
                };
                let Some(ak) = relay_access_key
                    .as_deref()
                    .and_then(|s| relay::parse_access_key(s).ok())
                else {
                    return json!({ "ok": false, "error": "缺少有效的中继接入密钥" }).to_string();
                };
                let Some(rdev) = relay_device_id
                    .as_deref()
                    .and_then(|s| Uuid::parse_str(s.trim()).ok())
                else {
                    return json!({ "ok": false, "error": "缺少目标设备中继标识" }).to_string();
                };
                let trust = match crate::configured_relay_trust(
                    relay_pinned_cert.as_deref(),
                    relay_cert_sha256.as_deref(),
                ) {
                    Ok(trust) => trust,
                    Err(err) => {
                        return json!({ "ok": false, "error": err.to_string() }).to_string();
                    }
                };

                let rb_res = if tokio::runtime::Handle::try_current().is_ok() {
                    std::thread::scope(|s| {
                        s.spawn(|| {
                            runtime.block_on(RelayViewerBridge::start(RelayViewerConfig {
                                endpoint: ep,
                                credential: RelayCredential::AccessKey(ak),
                                device_id: rdev,
                                trust,
                                udp_enabled: false,
                                peer_assist: RelayPeerAssistMode::Off,
                                on_peer_path: None,
                            }))
                        })
                        .join()
                        .expect("relay mapping bridge")
                    })
                } else {
                    runtime.block_on(RelayViewerBridge::start(RelayViewerConfig {
                        endpoint: ep,
                        credential: RelayCredential::AccessKey(ak),
                        device_id: rdev,
                        trust,
                        udp_enabled: false,
                        peer_assist: RelayPeerAssistMode::Off,
                        on_peer_path: None,
                    }))
                };
                match rb_res {
                    Ok(rb) => {
                        let arc_rb = Arc::new(rb);
                        dial_host = "127.0.0.1".into();
                        dial_port = arc_rb.local_port();
                        relay_bridge = Some(arc_rb);
                    }
                    Err(err) => {
                        return json!({ "ok": false, "error": err.to_string() }).to_string();
                    }
                }
            }

            let _guard = runtime.enter();
            let mapping = PortMappingViewerConfig {
                remote_host: dial_host,
                remote_port: dial_port,
                key,
                target: target.clone(),
                local_port,
                device_id: dev_uuid,
                on_state: None,
            };
            let viewer = if relay_bridge.is_none()
                && tailnet_bridge.is_none()
                && quietdesk_core::outbound_proxy::required(
                    quietdesk_core::outbound_proxy::Scope::Direct,
                ) {
                PortMappingViewer::start_device(mapping, None)
            } else {
                PortMappingViewer::start(mapping)
            };
            let active = ActivePortMapping {
                target_host: target.host().to_string(),
                target_port: target.port(),
                viewer,
                relay_bridge,
                tailnet_bridge,
                account_route: None,
                account_watch: None,
            };
            let snap = mapping_entry_json(&id, &active);
            MAPPINGS.lock().unwrap().insert(id, active);
            json!({ "ok": true, "mapping": snap }).to_string()
        }
        PortMappingCmd::Status { id } => {
            let guard = MAPPINGS.lock().unwrap();
            if let Some(rule_id) = id {
                match guard.get(&rule_id) {
                    Some(entry) => json!({ "ok": true, "mapping": mapping_entry_json(&rule_id, entry) }).to_string(),
                    None => json!({ "ok": true, "mapping": { "id": rule_id, "state": "stopped", "boundPort": 0, "connections": 0 } }).to_string(),
                }
            } else {
                let list: Vec<Value> = guard
                    .iter()
                    .map(|(k, v)| mapping_entry_json(k, v))
                    .collect();
                json!({ "ok": true, "mappings": list }).to_string()
            }
        }
        PortMappingCmd::Stop { id } => {
            MAPPINGS.lock().unwrap().remove(&id);
            json!({ "ok": true }).to_string()
        }
        PortMappingCmd::StopAll => {
            MAPPINGS.lock().unwrap().clear();
            json!({ "ok": true }).to_string()
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn mapping_start_keeps_both_relay_pin_encodings() {
        let base = json!({
            "op": "start", "id": "fixture", "host": "127.0.0.1",
            "targetHost": "127.0.0.1", "targetPort": 9191,
        });
        let mut legacy = base.clone();
        legacy["relayPinnedCert"] = json!("fixture-der");
        let PortMappingCmd::Start(legacy) = serde_json::from_value(legacy).unwrap() else {
            panic!("expected a legacy mapping start");
        };
        assert_eq!(legacy.relay_pinned_cert.as_deref(), Some("fixture-der"));
        assert!(legacy.relay_cert_sha256.is_none());

        let mut synced = base;
        let pin = "aa".repeat(32);
        synced["relayCertSHA256"] = json!(pin);
        let PortMappingCmd::Start(synced) = serde_json::from_value(synced).unwrap() else {
            panic!("expected an account relay mapping start");
        };
        assert!(synced.relay_pinned_cert.is_none());
        assert_eq!(synced.relay_cert_sha256.as_deref(), Some(pin.as_str()));
    }
}
