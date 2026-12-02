mod discovery;
use super::account_id_ui::pick_option;
use super::util::wide;
pub(super) use discovery::discover;
use std::io;
use std::net::{Ipv4Addr, SocketAddrV4, UdpSocket};
use windows::Win32::Foundation::*;
use windows::Win32::NetworkManagement::IpHelper::*;
use windows::Win32::NetworkManagement::Ndis::IfOperStatusUp;
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

const LAN_TITLE: PCWSTR = w!("QuietDesk · 局域网工具");

#[derive(Clone)]
struct Adapter {
    index: u32,
    name: String,
    ip: Ipv4Addr,
    prefix: u32,
}

impl Adapter {
    fn broadcast(&self) -> Ipv4Addr {
        (u32::from(self.ip) | (u32::MAX >> self.prefix)).into()
    }

    fn verify_current(&self) -> Result<(), String> {
        if adapters()
            .map_err(|error| format!("无法读取本地网卡：{error}"))?
            .iter()
            .any(|current| current.index == self.index && current.ip == self.ip && current.prefix == self.prefix)
        {
            Ok(())
        } else {
            Err("所选网卡已更改，请重新选择本地网络。".into())
        }
    }
}

fn adapters() -> io::Result<Vec<Adapter>> {
    let mut size = 0;
    let status = unsafe { GetIpAddrTable(None, &mut size, false) };
    if status != ERROR_INSUFFICIENT_BUFFER.0 {
        return Err(io::Error::from_raw_os_error(status as i32));
    }
    let mut words = vec![0u32; (size as usize).div_ceil(size_of::<u32>())];
    let table = words.as_mut_ptr().cast::<MIB_IPADDRTABLE>();
    let status = unsafe { GetIpAddrTable(Some(table), &mut size, false) };
    if status != 0 {
        return Err(io::Error::from_raw_os_error(status as i32));
    }
    let offset = std::mem::offset_of!(MIB_IPADDRTABLE, table);
    let count = (words[0] as usize).min((size as usize).saturating_sub(offset) / size_of::<MIB_IPADDRROW_XP>());
    let rows = unsafe { std::slice::from_raw_parts(words.as_ptr().byte_add(offset).cast::<MIB_IPADDRROW_XP>(), count) };
    Ok(rows
        .iter()
        .filter_map(|row| {
            let ip = Ipv4Addr::from(row.dwAddr.to_ne_bytes());
            let mask = u32::from_be(row.dwMask);
            let prefix = mask.leading_ones();
            if !(ip.is_private() || ip.is_link_local()) || !(1..=30).contains(&prefix) || mask != u32::MAX << (32 - prefix) {
                return None;
            }
            let network: Ipv4Addr = (u32::from(ip) & mask).into();
            let broadcast: Ipv4Addr = (u32::from(ip) | !mask).into();
            if !(network.is_private() && broadcast.is_private() || network.is_link_local() && broadcast.is_link_local()) {
                return None;
            }
            let mut details = MIB_IF_ROW2 { InterfaceIndex: row.dwIndex, ..Default::default() };
            if unsafe { GetIfEntry2(&mut details) } != ERROR_SUCCESS
                || details.OperStatus != IfOperStatusUp
                || !matches!(details.Type, MIB_IF_TYPE_ETHERNET | IF_TYPE_IEEE80211)
                || details.InterfaceAndOperStatusFlags._bitfield & 1 == 0
            // HardwareInterface
            {
                return None;
            }
            let name = String::from_utf16_lossy(details.Alias.split(|&ch| ch == 0).next()?);
            Some(Adapter { index: row.dwIndex, name, ip, prefix })
        })
        .collect())
}

fn choose_adapter(parent: HWND) -> Result<Option<Adapter>, String> {
    let adapters = adapters().map_err(|error| format!("无法读取本地网卡：{error}"))?;
    if adapters.is_empty() {
        return Err("没有可用的以太网或 Wi-Fi 私有 IPv4 网卡。".into());
    }
    let labels: Vec<_> = adapters.iter().map(|adapter| format!("{}（{}/{}）", adapter.name, adapter.ip, adapter.prefix)).collect();
    let options: Vec<_> = labels.iter().map(String::as_str).collect();
    Ok(pick_option(parent, LAN_TITLE, w!("选择要使用的本地网络"), &options).map(|index| adapters[index].clone()))
}

fn parse_mac(text: &str) -> Option<[u8; 6]> {
    let text = text.trim();
    let hex = if text.len() == 17 {
        let separator = text.as_bytes()[2];
        if !matches!(separator, b':' | b'-') {
            return None;
        }
        let parts: Vec<_> = text.split(char::from(separator)).collect();
        if parts.len() != 6 || parts.iter().any(|part| part.len() != 2) {
            return None;
        }
        parts.concat()
    } else {
        text.to_owned()
    };
    if hex.len() != 12 || !hex.as_bytes().iter().all(u8::is_ascii_hexdigit) {
        return None;
    }
    let mut mac = [0; 6];
    for (index, byte) in mac.iter_mut().enumerate() {
        *byte = u8::from_str_radix(&hex[index * 2..index * 2 + 2], 16).ok()?;
    }
    (mac != [0; 6] && mac[0] & 1 == 0).then_some(mac)
}

fn magic_packet(mac: [u8; 6]) -> [u8; 102] {
    let mut packet = [0xff; 102];
    for target in packet[6..].chunks_exact_mut(6) {
        target.copy_from_slice(&mac);
    }
    packet
}

pub(super) fn wake(parent: HWND) -> Result<Option<&'static str>, String> {
    let Some(adapter) = choose_adapter(parent)? else { return Ok(None) };
    let mut mac = [0; 6];
    let instance = unsafe { GetModuleHandleW(None) }.map_err(|error| error.to_string())?;
    let result =
        unsafe { DialogBoxParamW(Some(instance.into()), PCWSTR(202usize as _), Some(parent), Some(wake_proc), LPARAM((&mut mac as *mut [u8; 6]) as isize)) };
    match result {
        -1 => return Err(io::Error::last_os_error().to_string()),
        result if result == IDOK.0 as isize => {}
        _ => return Ok(None),
    }
    // The selected interface may have changed while the confirmation dialog was open.
    adapter.verify_current()?;
    let socket = UdpSocket::bind((adapter.ip, 0)).map_err(|err| err.to_string())?;
    socket.set_broadcast(true).map_err(|err| err.to_string())?;
    socket.send_to(&magic_packet(mac), SocketAddrV4::new(adapter.broadcast(), 9)).map_err(|err| format!("唤醒包发送失败：{err}"))?;
    Ok(Some("已发送唤醒包，目标是否上线需另行确认。"))
}

unsafe extern "system" fn wake_proc(dialog: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> isize {
    unsafe {
        match message {
            WM_INITDIALOG => {
                SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
                SendDlgItemMessageW(dialog, 501, EM_SETLIMITTEXT, WPARAM(24), LPARAM(0));
                1
            }
            WM_COMMAND if wparam.0 as u16 == IDOK.0 as u16 => {
                let mut buffer = [0u16; 25];
                let len = GetDlgItemTextW(dialog, 501, &mut buffer) as usize;
                if let Some(mac) = parse_mac(&String::from_utf16_lossy(&buffer[..len])) {
                    *(GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut [u8; 6]) = mac;
                    let _ = EndDialog(dialog, IDOK.0 as isize);
                } else {
                    let _ = SetDlgItemTextW(dialog, 502, w!("请输入有效的单播 MAC 地址，如 02:12:34:56:78:9A。"));
                }
                1
            }
            WM_CLOSE | WM_COMMAND if message == WM_CLOSE || wparam.0 as u16 == IDCANCEL.0 as u16 => {
                let _ = EndDialog(dialog, IDCANCEL.0 as isize);
                1
            }
            _ => 0,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn wake_packet_arrives_over_synthetic_loopback() {
        let mac = parse_mac("02:12:34:56:78:9A").unwrap();
        assert_eq!(parse_mac("02123456789a"), Some(mac));
        assert!(parse_mac("02:12-34:56:78:9A").is_none());
        assert!(parse_mac("ff:ff:ff:ff:ff:ff").is_none());
        let receiver = UdpSocket::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
        receiver.set_read_timeout(Some(std::time::Duration::from_secs(2))).unwrap();
        let sender = UdpSocket::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
        sender.send_to(&magic_packet(mac), receiver.local_addr().unwrap()).unwrap();
        let mut packet = [0; 128];
        let length = receiver.recv(&mut packet).unwrap();
        assert_eq!(length, 102);
        assert_eq!(packet[..6], [0xff; 6]);
        assert!(packet[6..length].chunks_exact(6).all(|bytes| bytes == mac));
    }

    #[test]
    fn broadcast_uses_selected_adapter_prefix() {
        let adapter = Adapter { index: 1, name: "SYNTHETIC".into(), ip: Ipv4Addr::new(192, 168, 4, 130), prefix: 25 };
        assert_eq!(adapter.broadcast(), Ipv4Addr::new(192, 168, 4, 255));
    }
}
