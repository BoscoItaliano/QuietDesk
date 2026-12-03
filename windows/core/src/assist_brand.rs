use crate::error::{DeskError, Result};
use crate::update::{decode_base64_strict, parse_http_url_authority};
use openssl::pkey::{Id, PKey};
use openssl::sign::Verifier;
use serde::{Deserialize, Serialize};

use std::io::Cursor;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use uuid::Uuid;

pub const MAX_ENVELOPE: usize = 48 * 1024;
pub const MAX_ANCHOR: usize = 1024;
pub const EXPIRED: &str = "协助品牌配置已过期，请获取新版协助包。";

#[derive(Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Brand {
    version: u32,
    pub organization_id: String,
    pub server_id: String,
    pub origin: String,
    pub name: String,
    pub profile: Profile,
    expires_at: i64,
    #[serde(rename = "supportURL")]
    pub support_url: Option<String>,
    #[serde(rename = "logoPNG")]
    logo_png: Option<String>,
}

#[derive(Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum Profile {
    ViewOnly,
    ViewAndControl,
}

#[derive(Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct PublicTrust {
    organization_id: String,
    public_key: String,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Envelope {
    payload: String,
    signature: String,
}

impl Brand {
    pub fn verify(bytes: &[u8], anchor: &[u8]) -> Result<(Self, PublicTrust)> {
        let invalid = || DeskError::invalid("协助品牌配置无效或签名无法验证，请向服务方获取原始协助包。");
        if bytes.len() > MAX_ENVELOPE || anchor.len() > MAX_ANCHOR {
            return Err(invalid());
        }
        let trust: PublicTrust = serde_json::from_slice(anchor).map_err(|_| invalid())?;
        let envelope: Envelope = serde_json::from_slice(bytes).map_err(|_| invalid())?;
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
        Ok((brand, trust))
    }

    pub fn remaining(&self) -> Result<Duration> {
        let expired = || DeskError::invalid(EXPIRED);
        let now = SystemTime::now().duration_since(UNIX_EPOCH).map_err(|_| expired())?;
        let expiry = Duration::from_secs(u64::try_from(self.expires_at).map_err(|_| expired())?);
        expiry.checked_sub(now).filter(|remaining| !remaining.is_zero()).ok_or_else(expired)
    }
}

pub fn hidden_character(c: char) -> bool {
    c.is_control() || matches!(c, '\u{061c}' | '\u{200b}'..='\u{200f}' | '\u{2028}'..='\u{202e}' | '\u{2060}'..='\u{206f}' | '\u{feff}')
}

fn valid_https(url: &str, origin: bool) -> bool {
    let Some(endpoint) = url.strip_prefix("https://") else { return false };
    let authority = endpoint.split(['/', '?']).next().unwrap_or_default();
    parse_http_url_authority(&format!("https://{authority}"), true).is_ok()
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

#[cfg(test)]
mod tests {
    use super::*;
    use openssl::{base64::encode_block, sign::Signer};
    use serde_json::json;

    fn signed(support: &str) -> (Vec<u8>, Vec<u8>) {
        let id = "00000000-0000-4000-8000-00000000000a";
        let key = PKey::generate_ed25519().unwrap();
        let payload = serde_json::to_vec(&json!({
            "version": 1, "organizationId": id, "serverId": "0123456789abcdef0123456789abcdef",
            "origin": "https://[::1]:8443", "name": "Synthetic brand", "profile": "view-only",
            "expiresAt": 4102444800_i64, "supportURL": support
        }))
        .unwrap();
        let mut signer = Signer::new_without_digest(&key).unwrap();
        let signature = signer.sign_oneshot_to_vec(&payload).unwrap();
        let envelope = json!({"payload": encode_block(&payload), "signature": encode_block(&signature)});
        let settings = json!({"organizationId": id, "publicKey": encode_block(&key.raw_public_key().unwrap()), "unrelated": "test-only"});
        (serde_json::to_vec(&envelope).unwrap(), serde_json::to_vec(&settings).unwrap())
    }

    #[test]
    fn a_signed_v1_support_url_is_validated_and_only_public_trust_fields_are_staged() {
        let (envelope, anchor) = signed("https://example.test/support?lang=zh");
        let (brand, public) = Brand::verify(&envelope, &anchor).unwrap();
        assert_eq!(brand.support_url.as_deref(), Some("https://example.test/support?lang=zh"));
        let staged = serde_json::to_value(public).unwrap();
        assert_eq!(staged.as_object().unwrap().len(), 2);
        assert!(staged.get("publicKey").is_some() && staged.get("organizationId").is_some());
        for url in ["http://example.test/support", "https://:443/help", "https://user@example.test/help", "https://example.test:70000/"] {
            let (bytes, anchor) = signed(url);
            assert!(Brand::verify(&bytes, &anchor).is_err(), "{url}");
        }
    }
}
