use openssl::pkey::{Id, PKey};
use openssl::sign::Verifier;
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::update::decode_base64_strict;
use serde::Deserialize;
use std::fs::File;
use std::io::{Cursor, Read};
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use uuid::Uuid;

const MANIFEST: &str = "assist-brand.json";
const MAX_ENVELOPE: u64 = 48 * 1024;
const TRUST: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/assist-brand-trust.json"));
const PINNED: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/assist-brand-pinned.json"));
pub(super) const EXPIRED: &str = "协助品牌配置已过期，请获取新版协助包。";

#[derive(Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub(super) struct Brand {
    version: u32,
    pub organization_id: String,
    pub server_id: String,
    pub origin: String,
    pub name: String,
    pub profile: Profile,
    expires_at: i64,
    support_url: Option<String>,
    #[serde(rename = "logoPNG")]
    logo_png: Option<String>,
}

#[derive(Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub(super) enum Profile {
    ViewOnly,
    ViewAndControl,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Trust {
    organization_id: String,
    public_key: String,
}

#[derive(Deserialize)]
struct Envelope {
    payload: String,
    signature: String,
}

impl Brand {
    pub fn load() -> Result<Option<Self>> {
        let path = std::env::current_exe()?.with_file_name(MANIFEST);
        let file = match File::open(path) {
            Ok(file) => file,
            Err(error) if error.kind() == std::io::ErrorKind::NotFound && TRUST.is_empty() => return Ok(None),
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => {
                return Err(DeskError::invalid("缺少协助品牌配置，请完整解压由服务方提供的协助包。"));
            }
            Err(_) => return Err(DeskError::invalid("无法读取协助品牌配置。")),
        };
        if TRUST.is_empty() {
            return Err(DeskError::invalid("此协助包没有内置品牌发行方，无法加载手动添加的品牌配置。"));
        }
        let mut bytes = Vec::new();
        let invalid = || DeskError::invalid("协助品牌配置无效或签名无法验证，请向服务方获取原始协助包。");
        file.take(MAX_ENVELOPE + 1).read_to_end(&mut bytes).map_err(|_| invalid())?;
        if bytes.len() as u64 > MAX_ENVELOPE {
            return Err(invalid());
        }
        let trust: Trust = serde_json::from_slice(TRUST).map_err(|_| invalid())?;
        let envelope: Envelope = serde_json::from_slice(&bytes).map_err(|_| invalid())?;
        let payload = decode_base64_strict(&envelope.payload).ok_or_else(invalid)?;
        let signature = decode_base64_strict(&envelope.signature).ok_or_else(invalid)?;
        let public_key = decode_base64_strict(&trust.public_key).ok_or_else(invalid)?;
        let key = PKey::public_key_from_raw_bytes(&public_key, Id::ED25519).map_err(|_| invalid())?;
        let mut verifier = Verifier::new_without_digest(&key).map_err(|_| invalid())?;
        if !verifier.verify_oneshot(&signature, &payload).map_err(|_| invalid())? {
            return Err(invalid());
        }
        let brand: Self = serde_json::from_slice(&payload).map_err(|_| invalid())?;
        if brand.organization_id != trust.organization_id {
            return Err(DeskError::invalid("协助品牌配置的组织与此协助包不匹配。"));
        }
        if brand.version != 1
            || !Uuid::parse_str(&brand.organization_id).is_ok_and(|id| id.to_string() == brand.organization_id)
            || brand.server_id.len() != 32
            || !brand.server_id.bytes().all(|b| b.is_ascii_digit() || matches!(b, b'a'..=b'f'))
            || !valid_https(&brand.origin, true)
            || brand.support_url.as_deref().is_some_and(|url| !valid_https(url, false))
            || !(1..=48).contains(&brand.name.chars().count())
            || brand.name.trim().is_empty()
            || brand.name.chars().any(hidden_character)
            || brand.logo_png.as_deref().is_some_and(|logo| !valid_logo(logo))
        {
            return Err(invalid());
        }
        brand.remaining()?;
        if bytes != PINNED {
            return Err(DeskError::invalid("协助品牌配置与此协助包不一致，请重新解压原始协助包。"));
        }
        Ok(Some(brand))
    }

    pub fn remaining(&self) -> Result<Duration> {
        let expired = || DeskError::invalid(EXPIRED);
        let now = SystemTime::now().duration_since(UNIX_EPOCH).map_err(|_| expired())?;
        let expiry = Duration::from_secs(u64::try_from(self.expires_at).map_err(|_| expired())?);
        expiry.checked_sub(now).filter(|remaining| !remaining.is_zero()).ok_or_else(expired)
    }
}

pub(super) fn hidden_character(c: char) -> bool {
    c.is_control() || matches!(c, '\u{061c}' | '\u{200b}'..='\u{200f}' | '\u{2028}'..='\u{202e}' | '\u{2060}'..='\u{206f}' | '\u{feff}')
}

fn valid_https(url: &str, origin: bool) -> bool {
    let Some(endpoint) = url.strip_prefix("https://") else { return false };
    let authority = endpoint.split(['/', '?']).next().unwrap_or_default();
    !authority.is_empty()
        && !authority.contains('@')
        && !url.contains(['#', '\\'])
        && !url.chars().any(|c| c.is_whitespace() || hidden_character(c))
        && (!origin || authority == endpoint)
}

fn valid_logo(encoded: &str) -> bool {
    let Some(bytes) = decode_base64_strict(encoded).filter(|bytes| bytes.len() <= 24 * 1024) else { return false };
    let decoder = png::Decoder::new_with_limits(Cursor::new(bytes), png::Limits { bytes: 1024 * 1024 });
    let Ok(mut reader) = decoder.read_info() else { return false };
    let info = reader.info();
    if !(1..=256).contains(&info.width) || !(1..=256).contains(&info.height) || info.animation_control.is_some() {
        return false;
    }
    reader.output_buffer_size().is_some_and(|size| reader.next_frame(&mut vec![0; size]).is_ok())
}
