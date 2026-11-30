use super::account::{Account, LineLease, Membership, unix_time};
use quietdesk_core::account::{AccountBridge, AccountCredential, AccountDevice, AccountRoute, ExchangeResult, RoutePlan};
use quietdesk_core::account_exchange::request_account;
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::tls::{self, CredentialScope, SecureStream};
use quietdesk_core::viewer::{ViewerEnd, read_initial_hello};
use quietdesk_core::wire::Message;
use serde_json::json;
use std::net::{Ipv4Addr, SocketAddr};
use std::sync::Mutex;
use std::time::Duration;
use tokio::net::TcpStream;

pub(super) struct ViewerTarget {
    account: Account,
    membership: Membership,
    device: AccountDevice,
    cached: Mutex<Option<(AccountRoute, AccountCredential, i64)>>,
}

pub(super) struct ViewerRoute {
    pub credential: AccountCredential,
    account: Account,
    membership: Membership,
    device: AccountDevice,
    route: AccountRoute,
    _lease: Option<LineLease>,
    started: i64,
    cutoff: i64,
}

struct Dial {
    endpoint: SocketAddr,
    lease: Option<LineLease>,
}

impl ViewerTarget {
    pub fn new(account: Account, membership: Membership, device: AccountDevice) -> Self {
        Self { account, membership, device, cached: Mutex::new(None) }
    }

    pub fn address(&self) -> String {
        quietdesk_core::account::account_address(self.device.nid)
    }

    pub(super) async fn connect(&self) -> Result<(SecureStream, Message, ViewerRoute)> {
        let Some(cutoff) = self.account.peer_cutoff(&self.membership, self.device.uuid) else {
            return Err(DeskError::invalid("此设备已被移出账号或本机登录已失效"));
        };
        let cached = self.cached.lock().unwrap().clone();
        if let Some((route, credential, cached_cutoff)) = cached
            && cutoff <= cached_cutoff
            && credential.exp > unix_time()
            && let Ok(dial) = self.prepare_route(&route).await
            && let Ok((stream, hello)) = trusted(dial.endpoint, &credential).await
        {
            if !self.current_at(cached_cutoff) {
                return Err(DeskError::invalid("账号状态在重连期间发生变化"));
            }
            return Ok((stream, hello, self.connection(route, credential, dial.lease, cached_cutoff)));
        }
        self.cached.lock().unwrap().take();

        let account = self.account.clone();
        let peer = self.device.uuid;
        let response = tokio::task::spawn_blocking(move || account.request("account.routes", json!({"uuid":peer})))
            .await
            .map_err(|_| DeskError::platform("无法读取账号线路"))?
            .map_err(|error| DeskError::invalid(format!("无法连接「{}」：{error}", self.device.name)))?;
        let plan: RoutePlan = serde_json::from_value(response).map_err(|_| DeskError::invalid("账号线路计划无效"))?;
        let routes = match plan {
            RoutePlan::Account { target, routes } if target.uuid == self.device.uuid && !routes.is_empty() => routes,
            _ => return Err(DeskError::invalid(format!("无法连接「{}」：没有可用线路", self.device.name))),
        };

        let mut all_closed_after_prefix = true;
        for route in routes {
            let dial = match self.prepare_route(&route).await {
                Ok(dial) => dial,
                Err(_) => {
                    all_closed_after_prefix = false;
                    continue;
                }
            };
            let tcp = match connect_tcp(dial.endpoint, Duration::from_millis(if matches!(route, AccountRoute::Lan { .. }) { 1500 } else { 5000 })).await {
                Ok(tcp) => tcp,
                Err(_) => {
                    all_closed_after_prefix = false;
                    continue;
                }
            };
            let exchange = match request_account(tcp, &self.account, self.device.uuid).await {
                Ok(result) => result,
                Err(error) if error.retry_next_route() => {
                    all_closed_after_prefix &= error.closed_after_prefix();
                    continue;
                }
                Err(error) => return Err(DeskError::invalid(error.to_string())),
            };
            let credential = match exchange {
                ExchangeResult::Approved { credential, host }
                    if host.uuid == self.device.uuid && credential.scope == CredentialScope::Full && credential.exp > unix_time() && !credential.persistent =>
                {
                    credential
                }
                ExchangeResult::Approved { .. } => return Err(DeskError::invalid("账号会话凭据无效")),
                ExchangeResult::Rejected(rejection) => return Err(DeskError::invalid(rejection.message)),
            };
            let (stream, hello) = trusted(dial.endpoint, &credential).await?;
            if !self.current_at(cutoff) {
                return Err(DeskError::invalid("账号状态在握手期间发生变化"));
            }
            *self.cached.lock().unwrap() = Some((route.clone(), credential.clone(), cutoff));
            return Ok((stream, hello, self.connection(route, credential, dial.lease, cutoff)));
        }
        let error = if all_closed_after_prefix {
            "对端版本不支持账号直连，请升级对端或改用配对码连接。".into()
        } else {
            format!("无法连接「{}」：没有可用线路", self.device.name)
        };
        Err(DeskError::Network(error))
    }

    async fn prepare_route(&self, route: &AccountRoute) -> Result<Dial> {
        match route {
            AccountRoute::Lan { host, port } if *port > 0 && !host.is_unspecified() && !host.is_multicast() => {
                Ok(Dial { endpoint: SocketAddr::new(*host, *port), lease: None })
            }
            AccountRoute::Line { line, ip, port } if *port > 0 => {
                let (account, line, ip, port) = (self.account.clone(), line.clone(), *ip, *port);
                let lease = tokio::task::spawn_blocking(move || account.line_open(&line, ip, port))
                    .await
                    .map_err(|_| DeskError::platform("无法打开账号线路"))?
                    .map_err(|error| DeskError::Network(error.message))?;
                Ok(Dial { endpoint: SocketAddr::from((Ipv4Addr::LOCALHOST, lease.port)), lease: Some(lease) })
            }
            _ => Err(DeskError::invalid("账号线路地址无效")),
        }
    }

    fn current_at(&self, cutoff: i64) -> bool {
        self.account.peer_cutoff(&self.membership, self.device.uuid).is_some_and(|current| current <= cutoff)
    }

    fn connection(&self, route: AccountRoute, credential: AccountCredential, lease: Option<LineLease>, cutoff: i64) -> ViewerRoute {
        ViewerRoute {
            credential,
            account: self.account.clone(),
            membership: self.membership.clone(),
            device: self.device.clone(),
            route,
            _lease: lease,
            started: unix_time(),
            cutoff,
        }
    }
}

async fn connect_tcp(endpoint: SocketAddr, timeout: Duration) -> Result<TcpStream> {
    let tcp = tokio::time::timeout(timeout, TcpStream::connect(endpoint)).await.map_err(|_| DeskError::Network("连接超时".into()))??;
    tcp.set_nodelay(true)?;
    Ok(tcp)
}

async fn trusted(endpoint: SocketAddr, credential: &AccountCredential) -> Result<(SecureStream, Message)> {
    let tcp = connect_tcp(endpoint, Duration::from_secs(8)).await?;
    let mut stream = tls::connect_trusted_on(tcp, credential.id, &credential.key).await?;
    let hello = read_initial_hello(&mut stream).await?;
    Ok((stream, hello))
}

impl ViewerRoute {
    pub fn label(&self) -> String {
        match &self.route {
            AccountRoute::Lan { .. } => "局域网直连".into(),
            AccountRoute::Line { line, .. } => self
                .account
                .snapshot()
                .and_then(|snapshot| snapshot.lines.iter().find(|item| item.id == *line).map(|item| item.name.clone()))
                .unwrap_or_else(|| if line == "platform" { "公共网络".into() } else { "账号线路".into() }),
            AccountRoute::Relay(_) => "平台中继".into(),
        }
    }

    pub fn valid(&self) -> bool {
        self.credential.exp > unix_time() && self.account.peer_cutoff(&self.membership, self.device.uuid).is_some_and(|current| current <= self.cutoff)
    }

    pub fn revoked_result() -> ViewerEnd {
        DeskError::invalid("设备已从账号移除，或账号会话已失效").into()
    }

    pub fn report(&self, end: &ViewerEnd) {
        let route = match &self.route {
            AccountRoute::Lan { .. } => "lan".into(),
            AccountRoute::Line { line, .. } => format!("line:{line}"),
            AccountRoute::Relay(_) => "relay".into(),
        };
        let result = if end.host_ended || end.local_stop { "ok" } else { "failed" };
        let params = json!({"peer":self.device.uuid,"role":"viewer","mode":"account","route":route,
                            "startedAt":self.started,"endedAt":unix_time().max(self.started),"result":result,"reason":""});
        let account = self.account.clone();
        let membership = self.membership.clone();
        drop(tokio::task::spawn_blocking(move || {
            if account.snapshot().and_then(|state| state.membership()).as_ref() == Some(&membership) {
                let _ = account.request("account.session.report", params);
            }
        }));
    }
}
