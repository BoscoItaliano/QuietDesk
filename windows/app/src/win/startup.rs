//! Read the same Run entry as the installer. Only a registration for this copy can be changed here.
use super::util::{from_wide, wide};
use std::io;
use windows::Win32::Foundation::{ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND};
use windows::Win32::System::Registry::{HKEY, HKEY_CURRENT_USER, HKEY_LOCAL_MACHINE, REG_SZ, RRF_RT_REG_SZ, RegDeleteKeyValueW, RegGetValueW, RegSetKeyValueW};
use windows::core::{PCWSTR, w};

const RUN: PCWSTR = w!("Software\\Microsoft\\Windows\\CurrentVersion\\Run");
const NAME: PCWSTR = w!("QuietDesk");
pub(super) const BACKGROUND: &str = "--background";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Startup {
    Off,
    User,
    AllUsers,
    OtherCopy,
    Unavailable,
}

impl Startup {
    pub fn enabled(self) -> bool {
        matches!(self, Self::User | Self::AllUsers)
    }

    pub fn editable(self) -> bool {
        matches!(self, Self::User | Self::Off)
    }

    pub fn current() -> Self {
        registration().map(|(state, _)| state).unwrap_or(Self::Unavailable)
    }
}

fn read(root: HKEY) -> io::Result<Option<String>> {
    let mut data = [0u16; 1024];
    let mut size = size_of_val(&data) as u32;
    let status = unsafe { RegGetValueW(root, RUN, NAME, RRF_RT_REG_SZ, None, Some(data.as_mut_ptr().cast()), Some(&mut size)) };
    if matches!(status, ERROR_FILE_NOT_FOUND | ERROR_PATH_NOT_FOUND) {
        return Ok(None);
    }
    status.ok()?;
    Ok(Some(from_wide(&data)))
}

fn classify(exe: &str, user: Option<&str>, machine: Option<&str>) -> Startup {
    let quoted = format!("\"{exe}\"");
    let background = format!("{quoted} {BACKGROUND}");
    let ours = |value: &str| [exe, &quoted, &background].iter().any(|cmd| cmd.eq_ignore_ascii_case(value.trim()));
    if machine.is_some_and(ours) {
        Startup::AllUsers
    } else if user.is_some_and(ours) {
        Startup::User
    } else if user.is_some() || machine.is_some() {
        Startup::OtherCopy
    } else {
        Startup::Off
    }
}

fn registration() -> io::Result<(Startup, String)> {
    let exe = std::env::current_exe()?;
    let exe = exe.to_str().ok_or_else(|| io::Error::other("无效的程序路径"))?;
    let state = classify(exe, read(HKEY_CURRENT_USER)?.as_deref(), read(HKEY_LOCAL_MACHINE)?.as_deref());
    Ok((state, format!("\"{exe}\" {BACKGROUND}")))
}

pub(super) fn set(enabled: bool) -> io::Result<()> {
    let (state, command) = registration()?;
    if !state.editable() {
        return Err(io::Error::other("自启动项由其他安装管理"));
    }
    if enabled {
        let command = wide(&command);
        if command.len() > 260 {
            return Err(io::Error::other("程序路径超过 Windows 自启动长度限制"));
        }
        unsafe { RegSetKeyValueW(HKEY_CURRENT_USER, RUN, NAME, REG_SZ.0, Some(command.as_ptr().cast()), size_of_val(command.as_slice()) as u32) }.ok()?;
    } else if state == Startup::User {
        unsafe { RegDeleteKeyValueW(HKEY_CURRENT_USER, RUN, NAME) }.ok()?;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn recognizes_only_this_copy_with_the_installer_or_legacy_command() {
        let exe = r"C:\Program Files\QuietDesk\QuietDesk.exe";
        let legacy = format!("\"{exe}\"");
        let background = format!("{legacy} --background");
        assert_eq!(classify(exe, None, None), Startup::Off);
        assert_eq!(classify(exe, Some(&legacy), None), Startup::User);
        assert_eq!(classify(exe, Some(&background.to_lowercase()), None), Startup::User);
        assert_eq!(classify(exe, None, Some(&background)), Startup::AllUsers);
        assert!(!Startup::AllUsers.editable());
        for other in [r"D:\QuietDesk.exe", &format!("{legacy} --unexpected"), &format!("{exe}.bak")] {
            assert_eq!(classify(exe, Some(other), None), Startup::OtherCopy);
            assert!(!classify(exe, Some(other), None).editable());
        }
    }
}
