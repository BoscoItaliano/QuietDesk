use crate::account::Bridge;
use quietdesk_core::PairingKey;
use quietdesk_core::account::{AccountBridge, AccountRoute, ExchangeResult, RoutePlan};
use quietdesk_core::account_exchange::request_account;
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::invitation::ConnectionInvitation;
use quietdesk_core::tailnet::parse_tailnet_address;
use quietdesk_core::tls::{self, CredentialScope, SecureStream};
use serde_json::json;
use std::net::{Ipv4Addr, SocketAddr};
use std::rc::Rc;
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tokio::net::TcpStream;
use uuid::Uuid;

pub enum Destination {
    Paired {
        host: String,
        port: u16,
        key: PairingKey,
    },
    Account(Uuid),
}

impl Destination {
    pub fn paired(host: &str, port: u16, key: PairingKey) -> Result<Self> {
        let host = ConnectionInvitation::new(host.trim(), port, &key)?.address;
        let host = parse_tailnet_address(&host)
            .map_err(DeskError::invalid)?
            .map_or(host, |(ip, _)| ip);
        Ok(Self::Paired { host, port, key })
    }

    pub fn invitation(text: &str) -> Result<Self> {
        let text = text.trim();
        // The shared parser expects the ASCII scheme before splitting the invitation.
        if !text
            .get(..ConnectionInvitation::PREFIX.len())
            .is_some_and(|prefix| prefix.eq_ignore_ascii_case(ConnectionInvitation::PREFIX))
        {
            return Err(DeskError::invalid(
                "Expected a QuietDesk pairing invitation",
            ));
        }
        let invite = ConnectionInvitation::parse(text)
            .ok_or_else(|| DeskError::invalid("Invalid QuietDesk pairing invitation"))?;
        Self::paired(
            &invite.address,
            invite.port,
            PairingKey::parse(&invite.code)?,
        )
    }
}

pub struct Target {
    destination: Destination,
    bridge: Option<Arc<Bridge>>,
}

impl Target {
    pub async fn open(destination: Destination) -> Result<Rc<Self>> {
        let bridge = if matches!(destination, Destination::Account(_)) {
            let bridge =
                tokio::task::spawn_blocking(|| Bridge::open().map_err(|error| error.to_string()))
                    .await
                    .map_err(|error| DeskError::platform(error.to_string()))?
                    .map_err(DeskError::platform)?;
            Some(Arc::new(bridge))
        } else {
            None
        };
        Ok(Rc::new(Self {
            destination,
            bridge,
        }))
    }

    pub async fn connect(&self) -> Result<Connection> {
        match &self.destination {
            Destination::Paired { host, port, key } => Ok(Connection {
                stream: tls::connect(host, *port, key).await?,
                _line: None,
            }),
            Destination::Account(id) => {
                self.account(
                    *id,
                    self.bridge.as_ref().expect("account target has a bridge"),
                )
                .await
            }
        }
    }

    async fn account(&self, id: Uuid, bridge: &Arc<Bridge>) -> Result<Connection> {
        let plan = request(bridge.clone(), "account.routes", json!({"uuid": id})).await?;
        let RoutePlan::Account { target, routes } = serde_json::from_value(plan)
            .map_err(|_| DeskError::invalid("Invalid account route plan"))?
        else {
            return Err(DeskError::invalid(
                "This destination requires a separate authentication flow",
            ));
        };
        if target.uuid != id {
            return Err(DeskError::invalid(
                "Account route referred to another device",
            ));
        }

        let mut failure =
            DeskError::invalid("No supported account LAN or embedded-line route is available");
        for route in routes {
            let (address, line) = match route {
                AccountRoute::Lan { host, port } => (SocketAddr::new(host, port), None),
                AccountRoute::Line { line, ip, port } => {
                    let bridge = bridge.clone();
                    let lease = tokio::task::spawn_blocking(move || {
                        LineLease::open(bridge, &line, ip, port)
                    })
                    .await
                    .map_err(|error| DeskError::platform(error.to_string()))?;
                    match lease {
                        Ok(lease) => (
                            SocketAddr::from((Ipv4Addr::LOCALHOST, lease.port)),
                            Some(lease),
                        ),
                        Err(error) => {
                            failure = error;
                            continue;
                        }
                    }
                }
                AccountRoute::Relay(_) => continue,
            };
            let tcp =
                match tokio::time::timeout(Duration::from_secs(8), TcpStream::connect(address))
                    .await
                {
                    Ok(Ok(tcp)) => tcp,
                    Ok(Err(error)) => {
                        failure = error.into();
                        continue;
                    }
                    Err(_) => {
                        failure = DeskError::Network("Account route timed out".into());
                        continue;
                    }
                };
            let credential = match request_account(tcp, bridge.as_ref(), id).await {
                Ok(ExchangeResult::Approved { credential, host })
                    if host.uuid == id
                        && host.nid == target.nid
                        && credential.scope == CredentialScope::Full
                        && !credential.persistent
                        && credential.exp > unix_time() =>
                {
                    credential
                }
                Ok(ExchangeResult::Approved { .. }) => {
                    return Err(DeskError::invalid("Invalid account session credential"));
                }
                Ok(ExchangeResult::Rejected(error)) => {
                    return Err(DeskError::invalid(error.message));
                }
                Err(error) if error.retry_next_route() => {
                    failure = DeskError::Network(error.to_string());
                    continue;
                }
                Err(error) => return Err(DeskError::invalid(error.to_string())),
            };
            let stream = tls::connect_trusted(
                &address.ip().to_string(),
                address.port(),
                credential.id,
                &credential.key,
            )
            .await?;
            return Ok(Connection {
                stream,
                _line: line,
            });
        }
        Err(failure)
    }
}

async fn request(
    bridge: Arc<Bridge>,
    operation: &'static str,
    params: serde_json::Value,
) -> Result<serde_json::Value> {
    tokio::task::spawn_blocking(move || bridge.request(operation, params))
        .await
        .map_err(|error| DeskError::platform(error.to_string()))?
        .map_err(|error| match error.code.as_str() {
            "no_route" => DeskError::Network(error.message),
            _ => DeskError::invalid(error.message),
        })
}

fn unix_time() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs() as i64
}

pub(super) struct LineLease {
    bridge: Arc<Bridge>,
    port: u16,
}

impl LineLease {
    fn open(bridge: Arc<Bridge>, line: &str, ip: std::net::IpAddr, port: u16) -> Result<Self> {
        let value = bridge
            .request(
                "account.line.open",
                json!({"line": line, "ip": ip, "port": port}),
            )
            .map_err(|error| DeskError::Network(error.message))?;
        let port = value["localPort"]
            .as_u64()
            .and_then(|port| u16::try_from(port).ok())
            .filter(|port| *port != 0)
            .ok_or_else(|| {
                DeskError::invalid("Account helper supplied an invalid loopback port")
            })?;
        Ok(Self { bridge, port })
    }
}

impl Drop for LineLease {
    fn drop(&mut self) {
        let _ = self
            .bridge
            .request("account.line.close", json!({"localPort": self.port}));
    }
}

pub(super) struct Connection {
    pub stream: SecureStream,
    pub _line: Option<LineLease>,
}
