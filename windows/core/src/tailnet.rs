//! Address, control-server origin, and peer selection shared by the embedded-node clients.

use crate::update::{ParsedHttpUrl, parse_http_url_authority};
use serde::{Deserialize, Serialize};
use std::net::Ipv4Addr;

#[derive(Clone, Copy, Debug, Eq, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum TailnetSource {
    Official,
    Custom,
}

impl TailnetSource {
    pub fn title(self) -> &'static str {
        match self {
            Self::Official => "官方 Tailscale",
            Self::Custom => "自建 Tailscale",
        }
    }
}

pub fn embedded_host(address: &str) -> Option<(&str, Option<TailnetSource>)> {
    let (prefix, host) = address.trim().split_once(':')?;
    if prefix.eq_ignore_ascii_case("tailscale") {
        Some((host.trim(), None))
    } else if prefix.eq_ignore_ascii_case("headscale") {
        Some((host.trim(), Some(TailnetSource::Custom)))
    } else {
        None
    }
}

pub fn parse_tailnet_address(address: &str) -> Result<Option<(String, Option<TailnetSource>)>, &'static str> {
    let Some((host, source)) = embedded_host(address) else { return Ok(None) };
    let ip = host
        .parse::<Ipv4Addr>()
        .ok()
        .filter(|address| matches!(address.octets(), [100, 64..=127, _, _]))
        .ok_or("请输入 tailscale: 或 headscale: 加上对方的 Tailscale IPv4 地址")?;
    Ok(Some((ip.to_string(), source)))
}

fn valid_dns_host(host: &str) -> bool {
    let host = host.strip_suffix('.').unwrap_or(host);
    !host.is_empty()
        && host.len() <= 253
        && (!host.bytes().all(|b| b.is_ascii_digit() || b == b'.') || host.parse::<Ipv4Addr>().is_ok())
        && host.split('.').all(|label| {
            (1..=63).contains(&label.len())
                && label.as_bytes()[0].is_ascii_alphanumeric()
                && label.as_bytes()[label.len() - 1].is_ascii_alphanumeric()
                && label.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-')
        })
}

fn valid_encoded_path(path: &str) -> bool {
    path.bytes().enumerate().all(|(i, byte)| {
        if byte == b'%' {
            return path.as_bytes().get(i + 1..i + 3).is_some_and(|digits| digits.iter().all(u8::is_ascii_hexdigit));
        }
        byte.is_ascii_alphanumeric() || b"/-._~!$&'()*+,;=:@".contains(&byte)
    })
}

fn control_origin(value: &str) -> Result<ParsedHttpUrl, &'static str> {
    const INVALID: &str = "自建 Tailscale 控制服务器需为 HTTPS 地址，且不能包含账号密码、查询参数或片段";
    let url = parse_http_url_authority(value, true).map_err(|_| INVALID)?;
    let accepted = url.scheme == "https" || (url.scheme == "http" && matches!(url.host.as_str(), "127.0.0.1" | "localhost"));
    if !accepted || url.query.is_some() || (!url.host.starts_with('[') && !valid_dns_host(&url.host)) || !valid_encoded_path(&url.path) {
        return Err(INVALID);
    }
    Ok(url)
}

pub fn normalized_control_url(value: &str) -> Result<String, &'static str> {
    let value = value.trim();
    if value.is_empty() {
        return Ok(String::new());
    }
    let url = control_origin(value)?;
    let mut canonical = format!("{}://{}", url.scheme, url.host);
    let default_port = if url.scheme == "https" { 443 } else { 80 };
    if let Some(port) = url.port.filter(|port| *port != default_port) {
        use std::fmt::Write;
        write!(&mut canonical, ":{port}").expect("writing to String cannot fail");
    }
    canonical.push_str(url.path.trim_end_matches('/'));
    Ok(canonical)
}

pub fn valid_auth_url(raw: &str, control_url: &str) -> Result<String, &'static str> {
    const INVALID: &str = "Tailscale 返回的网页登录地址不属于当前控制服务器";
    let without_fragment = raw.split_once('#').map_or(raw, |(url, _)| url);
    if raw.bytes().any(|b| b <= 0x20 || b >= 0x7F || b == b'\\') {
        return Err(INVALID);
    }
    let auth = parse_http_url_authority(without_fragment, true).map_err(|_| INVALID)?;
    if !valid_encoded_path(&auth.path) {
        return Err(INVALID);
    }
    let allowed = if control_url.trim().is_empty() {
        auth.scheme == "https" && matches!(auth.host.as_str(), "login.tailscale.com" | "controlplane.tailscale.com") && auth.effective_port() == 443
    } else {
        let control = control_origin(control_url.trim()).map_err(|_| INVALID)?;
        auth.scheme == control.scheme && auth.host == control.host && auth.effective_port() == control.effective_port()
    };
    if allowed { Ok(raw.to_owned()) } else { Err(INVALID) }
}

/// The two arguments are the online flags of matching peers. None marks a peer absent from that node's map.
pub fn ordered_sources(official: Option<bool>, custom: Option<bool>, preference: Option<TailnetSource>) -> Vec<TailnetSource> {
    use TailnetSource::{Custom, Official};
    match (official, custom) {
        (Some(official), Some(custom)) => {
            let primary = preference.unwrap_or(if custom && !official { Custom } else { Official });
            if primary == Official { vec![Official, Custom] } else { vec![Custom, Official] }
        }
        (Some(_), None) => vec![Official],
        (None, Some(_)) => vec![Custom],
        (None, None) => Vec::new(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn control_urls_and_login_origins_match() {
        assert_eq!(normalized_control_url("   "), Ok(String::new()));
        for (raw, expected) in [
            ("HTTPS://HS.Example.COM:443///", "https://hs.example.com"),
            ("https://Hs.Example.com:8443/control%2F///", "https://hs.example.com:8443/control%2F"),
            ("HTTP://LOCALHOST:80/", "http://localhost"),
            ("http://127.0.0.1:8080/test", "http://127.0.0.1:8080/test"),
            ("https://[2001:0DB8::001]:443/", "https://[2001:db8::1]"),
            ("https://hs.example.com/data/%E4%B8%AD", "https://hs.example.com/data/%E4%B8%AD"),
        ] {
            assert_eq!(normalized_control_url(raw).as_deref(), Ok(expected));
        }
        for illegal in [
            "http://hs.example.com",
            "https://u:p@hs.example.com",
            "https://hs.example.com:0",
            "https://hs.example.com?",
            "https://hs.example.com/#",
            "https://bad%40hs.example.com",
            "https://127.1",
            "https://[::1",
            "https://hs.example.com/%x",
            "https://hs.example.com/control[1]",
            "https://hs.example.com/控制",
            "file:///C:/test",
        ] {
            assert!(normalized_control_url(illegal).is_err(), "{illegal}");
        }
        assert!(valid_auth_url("https://LOGIN.TAILSCALE.COM:443/a/example", "").is_ok());
        assert!(valid_auth_url("https://controlplane.tailscale.com/auth", "").is_ok());
        assert!(valid_auth_url("https://hs.example.com:8443/login?challenge=x", "https://HS.example.com:8443/headscale").is_ok());
        assert!(valid_auth_url("http://localhost:8080/login", "http://LOCALHOST:8080/test").is_ok());
        for (raw, control) in [
            ("https://login.tailscale.com.evil.example/a/test", ""),
            ("https://login.tailscale.com:444/a/test", ""),
            ("https://u:p@login.tailscale.com/a/test", ""),
            ("https://hs.example.com/login", "https://hs.example.com:8443"),
            ("https://login.tailscale.com/login", "https://hs.example.com"),
            ("http://hs.example.com/login", "https://hs.example.com"),
            ("https://hs.example.com\\@evil.example/login", "https://hs.example.com"),
            ("https://user@hs.example.com/login", "https://hs.example.com"),
            ("file:///C:/test", "https://hs.example.com"),
        ] {
            assert!(valid_auth_url(raw, control).is_err(), "{raw}");
        }
    }

    #[test]
    fn candidate_order_respects_preference_only_for_collisions() {
        use TailnetSource::{Custom, Official};
        assert_eq!(ordered_sources(None, Some(false), Some(Official)), [Custom]);
        assert_eq!(ordered_sources(Some(true), None, Some(Custom)), [Official]);
        assert_eq!(ordered_sources(Some(true), Some(false), Some(Custom)), [Custom, Official]);
        assert_eq!(ordered_sources(Some(false), Some(true), Some(Official)), [Official, Custom]);
        assert_eq!(ordered_sources(Some(false), Some(true), None), [Custom, Official]);
        assert_eq!(ordered_sources(Some(true), Some(true), None), [Official, Custom]);
        assert!(ordered_sources(None, None, None).is_empty());
    }
}
