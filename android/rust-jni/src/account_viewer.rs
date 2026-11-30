//! Account route ownership and authenticated viewer dialing.

use crate::account_bridge::{self, Kernel, account_error};
use quietdesk_core::account::{
    AccountBridge, AccountCredential, AccountRoute, DeviceId, ExchangeMode, ExchangeResult,
    RoutePlan,
};
use quietdesk_core::account_exchange::{self, ExchangeError, ViewerExchangeError};
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::tls::{self, CredentialScope, SecureStream};
use quietdesk_core::viewer::read_initial_hello;
use quietdesk_core::wire::Message;
use serde::Deserialize;
use serde_json::json;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tokio::net::TcpStream;
use uuid::Uuid;

struct LineLease {
    kernel: Arc<Kernel>,
    local_port: u16,
}

impl Drop for LineLease {
    fn drop(&mut self) {
        let kernel = self.kernel.clone();
        let local_port = self.local_port;
        crate::RUNTIME.spawn_blocking(move || {
            let _ = kernel.request("account.line.close", json!({ "localPort": local_port }));
        });
    }
}

pub struct AuthorizedRoute {
    pub kernel: Arc<Kernel>,
    pub owner: Uuid,
    pub peer: Uuid,
    pub endpoint: SocketAddr,
    pub credential: AccountCredential,
    pub label: String,
    audit_route: String,
    _lease: Option<LineLease>,
}

impl AuthorizedRoute {
    pub fn report(&self, started_at: i64, result: &'static str) {
        let kernel = self.kernel.clone();
        let route = self.audit_route.clone();
        let peer = self.peer;
        crate::RUNTIME.spawn_blocking(move || {
            let _ = kernel.request("account.session.report", json!({
                "peer": peer, "role": "viewer", "mode": "account", "route": route,
                "startedAt": started_at, "endedAt": now().max(started_at), "result": result, "reason": ""
            }));
        });
    }
}

#[derive(Clone)]
struct CachedGrant {
    owner: Uuid,
    peer: Uuid,
    route: AccountRoute,
    credential: AccountCredential,
}

#[derive(Default)]
pub struct ReconnectGrant(Mutex<Option<CachedGrant>>);

pub fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs() as i64
}

struct RouteSocket {
    endpoint: SocketAddr,
    label: String,
    audit_route: String,
    lease: Option<LineLease>,
}

async fn open(kernel: &Arc<Kernel>, route: &AccountRoute) -> Result<RouteSocket> {
    match route {
        AccountRoute::Lan { host, port } => {
            if *port == 0 {
                return Err(DeskError::invalid("对端共享端口无效"));
            }
            Ok(RouteSocket {
                endpoint: SocketAddr::new(*host, *port),
                label: "局域网直连".into(),
                audit_route: "lan".into(),
                lease: None,
            })
        }
        AccountRoute::Line { line, ip, port } => {
            let line = line.clone();
            let ip = *ip;
            let port = *port;
            let kernel = kernel.clone();
            tokio::task::spawn_blocking(move || {
                #[derive(Deserialize)]
                #[serde(rename_all = "camelCase")]
                struct Response {
                    local_port: u16,
                }
                let reply = kernel
                    .request(
                        "account.line.open",
                        json!({ "line": line, "ip": ip, "port": port }),
                    )
                    .map_err(account_error)?;
                let response: Response = serde_json::from_value(reply)
                    .map_err(|_| DeskError::platform("账号线路返回的转接口无效"))?;
                if response.local_port == 0 {
                    return Err(DeskError::platform("账号线路返回的转接口无效"));
                }
                Ok(RouteSocket {
                    endpoint: SocketAddr::new(IpAddr::V4(Ipv4Addr::LOCALHOST), response.local_port),
                    label: if line == "platform" {
                        "公共网络".into()
                    } else {
                        "账号线路".into()
                    },
                    audit_route: format!("line:{line}"),
                    lease: Some(LineLease {
                        kernel,
                        local_port: response.local_port,
                    }),
                })
            })
            .await
            .map_err(|_| DeskError::platform("账号线路转接口线程中断"))?
        }
    }
}

async fn connect(endpoint: SocketAddr) -> Result<TcpStream> {
    tokio::time::timeout(Duration::from_millis(1500), TcpStream::connect(endpoint))
        .await
        .map_err(|_| DeskError::Network("连接对端超时".into()))?
        .map_err(DeskError::from)
}

async fn connect_control(
    endpoint: SocketAddr,
    credential: &AccountCredential,
) -> Result<(SecureStream, Message)> {
    let mut stream =
        tls::connect_trusted_on(connect(endpoint).await?, credential.id, &credential.key).await?;
    let hello = read_initial_hello(&mut stream).await?;
    Ok((stream, hello))
}

async fn get_plan(nid: DeviceId) -> Result<(Arc<Kernel>, Uuid, Uuid, RoutePlan)> {
    tokio::task::spawn_blocking(move || {
        let kernel = account_bridge::active()?;
        let (owner, peer) = kernel.target(nid)?;
        let payload = kernel
            .request("account.routes", json!({ "uuid": peer }))
            .map_err(account_error)?;
        let plan: RoutePlan = serde_json::from_value(payload)
            .map_err(|_| DeskError::platform("账号线路计划格式无效"))?;
        if plan.mode != ExchangeMode::Account
            || plan.target.uuid != peer
            || plan.target.nid != nid
            || plan.routes.is_empty()
        {
            return Err(DeskError::platform("账号线路计划与目标不匹配"));
        }
        Ok((kernel, owner, peer, plan))
    })
    .await
    .map_err(|_| DeskError::platform("获取账号线路的线程中断"))?
}

fn trusted_route(
    kernel: Arc<Kernel>,
    owner: Uuid,
    peer: Uuid,
    socket: RouteSocket,
    credential: AccountCredential,
) -> Result<AuthorizedRoute> {
    if credential.scope != CredentialScope::Full || credential.persistent || credential.exp <= now()
    {
        return Err(DeskError::Pairing("对端返回的账号会话凭据无效".into()));
    }
    if !kernel.permits(owner, peer) {
        return Err(DeskError::Pairing(
            "设备已被移出账号，或此设备已退出登录".into(),
        ));
    }
    Ok(AuthorizedRoute {
        kernel,
        owner,
        peer,
        endpoint: socket.endpoint,
        credential,
        label: socket.label,
        audit_route: socket.audit_route,
        _lease: socket.lease,
    })
}

async fn authorize(
    nid: DeviceId,
    cache: Option<&ReconnectGrant>,
) -> Result<(AuthorizedRoute, Option<(SecureStream, Message)>)> {
    let (kernel, owner, peer, mut plan) = get_plan(nid).await?;
    let cached = cache
        .and_then(|cache| cache.0.lock().unwrap().take())
        .filter(|grant| grant.owner == owner && grant.peer == peer && grant.credential.exp > now());
    if let Some(grant) = cached.as_ref()
        && let Some(index) = plan.routes.iter().position(|route| route == &grant.route)
    {
        plan.routes.swap(0, index);
    }
    let mut last_network_error = None;
    let mut closed_after_prefix = 0;
    let total = plan.routes.len();
    for route in plan.routes {
        let socket = match open(&kernel, &route).await {
            Ok(socket) => socket,
            Err(error) => {
                last_network_error = Some(error);
                continue;
            }
        };
        if let Some(grant) = cached.as_ref().filter(|grant| grant.route == route)
            && let Ok((stream, hello)) = connect_control(socket.endpoint, &grant.credential).await
        {
            let authorization =
                trusted_route(kernel, owner, peer, socket, grant.credential.clone())?;
            if let Some(cache) = cache {
                *cache.0.lock().unwrap() = Some(grant.clone());
            }
            return Ok((authorization, Some((stream, hello))));
        }

        let plain = match connect(socket.endpoint).await {
            Ok(plain) => plain,
            Err(error) => {
                last_network_error = Some(error);
                continue;
            }
        };
        let credential = match account_exchange::request_account(plain, kernel.as_ref(), peer).await
        {
            Ok(ExchangeResult::Approved { credential, host })
                if host.uuid == peer && host.nid == nid =>
            {
                credential
            }
            Ok(ExchangeResult::Approved { .. }) => {
                return Err(DeskError::Pairing("账号握手返回了错误的目标设备".into()));
            }
            Ok(ExchangeResult::Rejected(rejection)) => {
                return Err(DeskError::Pairing(rejection.message));
            }
            Err(error) if error.retry_next_route() => {
                if matches!(&error, ViewerExchangeError::BeforeHostReply {
                    prefix_sent: true,
                    source: ExchangeError::Io(io),
                } if matches!(io.kind(), std::io::ErrorKind::UnexpectedEof | std::io::ErrorKind::ConnectionReset | std::io::ErrorKind::BrokenPipe))
                {
                    closed_after_prefix += 1;
                }
                last_network_error = Some(DeskError::Network(error.to_string()));
                continue;
            }
            Err(error) => return Err(DeskError::Pairing(error.to_string())),
        };
        let authorization = trusted_route(kernel, owner, peer, socket, credential.clone())?;
        if let Some(cache) = cache {
            *cache.0.lock().unwrap() = Some(CachedGrant {
                owner,
                peer,
                route,
                credential,
            });
        }
        return Ok((authorization, None));
    }
    if closed_after_prefix == total {
        return Err(DeskError::Pairing(
            "对端版本不支持账号直连，请升级对端或改用配对码连接。".into(),
        ));
    }
    Err(last_network_error.unwrap_or_else(|| DeskError::Network("没有可用的账号线路".into())))
}

pub async fn viewer(
    nid: DeviceId,
    cache: &ReconnectGrant,
) -> Result<(SecureStream, Message, AuthorizedRoute)> {
    let (route, connected) = authorize(nid, Some(cache)).await?;
    let (stream, hello) = match connected {
        Some(connected) => connected,
        None => connect_control(route.endpoint, &route.credential).await?,
    };
    Ok((stream, hello, route))
}

pub async fn mapping(nid: DeviceId) -> Result<AuthorizedRoute> {
    authorize(nid, None).await.map(|(route, _)| route)
}
