//! Account addresses and JSON values exchanged with the account kernel.

use crate::error::{DeskError, Result};
use crate::pairing::PairingKey;
use crate::tls::CredentialScope;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::fmt;
use std::net::IpAddr;
use uuid::Uuid;

#[derive(Clone, Copy, Debug, Eq, Hash, PartialEq, Serialize, Deserialize)]
#[serde(try_from = "u32", into = "u32")]
pub struct DeviceId(u32);

impl DeviceId {
    pub fn parse(input: &str) -> Result<Self> {
        let mut value = 0;
        let mut digits = 0;
        for byte in input.bytes() {
            match byte {
                b' ' | b'-' => {}
                b'0'..=b'9' if digits < 9 => {
                    digits += 1;
                    value = value * 10 + u32::from(byte - b'0');
                }
                _ => return Err(Self::invalid()),
            }
        }
        Self::try_from(value)
    }

    fn invalid() -> DeskError {
        DeskError::invalid("设备 ID 应为 9 位数字，可用空格或连字符分隔")
    }

    pub fn grouped(self) -> String {
        format!("{} {:03} {:03}", self.0 / 1_000_000, self.0 / 1_000 % 1_000, self.0 % 1_000)
    }
}

impl TryFrom<u32> for DeviceId {
    type Error = DeskError;

    fn try_from(value: u32) -> Result<Self> {
        if (100_000_000..=999_999_999).contains(&value) { Ok(Self(value)) } else { Err(Self::invalid()) }
    }
}

impl From<DeviceId> for u32 {
    fn from(value: DeviceId) -> Self {
        value.0
    }
}

impl fmt::Display for DeviceId {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        self.0.fmt(f)
    }
}

/// Returns None for addresses handled by the existing LAN and tailnet dialers.
pub fn parse_account_address(address: &str) -> Result<Option<DeviceId>> {
    let Some((prefix, id)) = address.split_once(':') else { return Ok(None) };
    if prefix.eq_ignore_ascii_case("qd") { DeviceId::parse(id).map(Some) } else { Ok(None) }
}

pub fn account_address(device: DeviceId) -> String {
    format!("qd:{device}")
}

/// Desktop and mobile adapters own request IDs and unwrap the result or error in the kernel envelope.
pub trait AccountBridge: Send + Sync {
    fn request(&self, operation: &str, params: Value) -> std::result::Result<Value, AccountBridgeError>;
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize, thiserror::Error)]
#[error("{message}")]
pub struct AccountBridgeError {
    pub code: String,
    pub message: String,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ExchangeMode {
    Account,
    Code,
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
pub struct AccountDevice {
    pub uuid: Uuid,
    pub nid: DeviceId,
    pub name: String,
    pub platform: String,
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
pub struct RoutePlan {
    pub mode: ExchangeMode,
    pub target: AccountDevice,
    pub routes: Vec<AccountRoute>,
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum AccountRoute {
    Lan { host: IpAddr, port: u16 },
    Line { line: String, ip: IpAddr, port: u16 },
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(try_from = "CredentialFields")]
pub struct AccountCredential {
    pub id: Uuid,
    #[serde(with = "credential_key")]
    pub key: PairingKey,
    pub scope: CredentialScope,
    pub exp: i64,
    pub persistent: bool,
}

#[derive(Deserialize)]
struct CredentialFields {
    id: Uuid,
    #[serde(with = "credential_key")]
    key: PairingKey,
    scope: CredentialScope,
    exp: i64,
    persistent: bool,
}

impl TryFrom<CredentialFields> for AccountCredential {
    type Error = DeskError;

    fn try_from(fields: CredentialFields) -> Result<Self> {
        let CredentialFields { id, key, scope, exp, persistent } = fields;
        if id.is_nil() || exp < 0 || (exp == 0 && !persistent) {
            return Err(DeskError::invalid("账号会话凭据无效"));
        }
        Ok(Self { id, key, scope, exp, persistent })
    }
}

impl PartialEq for AccountCredential {
    fn eq(&self, other: &Self) -> bool {
        self.id == other.id
            && self.scope == other.scope
            && self.exp == other.exp
            && self.persistent == other.persistent
            && openssl::memcmp::eq(self.key.bytes(), other.key.bytes())
    }
}

impl Eq for AccountCredential {}

mod credential_key {
    use super::*;
    use serde::de::Error as _;

    pub fn serialize<S: serde::Serializer>(key: &PairingKey, serializer: S) -> std::result::Result<S::Ok, S::Error> {
        serializer.serialize_str(&openssl::base64::encode_block(key.bytes()))
    }

    pub fn deserialize<'de, D: serde::Deserializer<'de>>(deserializer: D) -> std::result::Result<PairingKey, D::Error> {
        let encoded = String::deserialize(deserializer)?;
        crate::update::decode_base64_strict(&encoded)
            .and_then(|bytes| bytes.try_into().ok())
            .map(PairingKey::from_bytes)
            .ok_or_else(|| D::Error::custom("invalid account credential key"))
    }
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
pub struct ExchangeRejection {
    pub reason: String,
    #[serde(default)]
    pub message: String,
    #[serde(default, rename = "retryAfter")]
    pub retry_after: u64,
}

#[derive(Clone, Debug, Eq, PartialEq)]
pub enum ExchangeResult {
    Approved { credential: AccountCredential, host: AccountDevice },
    Rejected(ExchangeRejection),
}

#[derive(Clone, Copy, Debug, Eq, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum DecisionAction {
    Approve,
    Confirm,
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
pub struct ExchangePeer {
    #[serde(flatten)]
    pub device: AccountDevice,
    pub account: String,
    #[serde(rename = "sameAccount")]
    pub same_account: bool,
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize, Deserialize)]
pub struct ExchangeDecision {
    pub mode: ExchangeMode,
    pub action: DecisionAction,
    pub scope: CredentialScope,
    pub exp: i64,
    #[serde(default, rename = "expiresInMs", skip_serializing_if = "Option::is_none")]
    pub expires_in_ms: Option<u64>,
    pub peer: ExchangePeer,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn account_address_canonicalizes_user_input() {
        let id = parse_account_address("QD:123-004 009 ").unwrap().unwrap();
        assert_eq!(account_address(id), "qd:123004009");
        assert_eq!(id.grouped(), "123 004 009");
        assert_eq!(parse_account_address("headscale:100.64.0.1").unwrap(), None);
        assert!(parse_account_address("qd:012345678").is_err());
        assert!(parse_account_address("qd:123\t456789").is_err());
        assert!(crate::invitation::ConnectionInvitation::new(&account_address(id), 5908, &PairingKey::generate().unwrap()).is_err());
    }

    #[test]
    fn route_plan_decodes_the_kernel_shape() {
        let plan: RoutePlan = serde_json::from_value(serde_json::json!({
            "mode": "account",
            "target": {"uuid": "226f289c-1bb9-43b9-b96f-c56287ecaf60", "nid": 987654321, "name": "客厅电脑", "platform": "windows"},
            "routes": [
                {"kind": "lan", "host": "192.168.1.9", "port": 5908},
                {"kind": "line", "line": "platform", "ip": "100.64.0.9", "port": 5908}
            ]
        }))
        .unwrap();
        assert_eq!(plan.target.nid.grouped(), "987 654 321");
        assert!(matches!(plan.routes.as_slice(), [AccountRoute::Lan { port: 5908, .. }, AccountRoute::Line { port: 5908, .. }]));
    }
}
