use quietdesk_core::account::AccountBridge;
use serde_json::{Value, json};
use std::ffi::{CString, c_char, c_int};
use std::os::unix::ffi::OsStrExt;

const ILLUSTRATION: &[u8] = include_bytes!("../../../Resources/DeskCoast.jpg");

unsafe extern "C" {
    fn qd_workbench(
        executable: *const c_char,
        version: *const c_char,
        illustration: *const u8,
        len: usize,
    ) -> c_int;
}

pub fn open() -> crate::Result<()> {
    let executable = CString::new(std::env::current_exe()?.as_os_str().as_bytes())?;
    let version = crate::version();
    let version = CString::new(format!("{} ({})", version.version, version.build))?;
    if unsafe {
        qd_workbench(
            executable.as_ptr(),
            version.as_ptr(),
            ILLUSTRATION.as_ptr(),
            ILLUSTRATION.len(),
        )
    } != 0
    {
        return Err("无法打开 QuietDesk 图形工作台".into());
    }
    Ok(())
}

#[derive(Debug, PartialEq)]
struct DeviceRow {
    id: uuid::Uuid,
    name: String,
    platform: &'static str,
    status: &'static str,
}

// Only canonical flags cross the private workbench subprocess boundary. No platform
// or status string from the directory is interpreted as UI markup or a CSS class.
fn device_rows(snapshot: &Value) -> impl Iterator<Item = DeviceRow> + '_ {
    snapshot["devices"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|device| device["self"] != true && device["representedBy"].is_null())
        .filter_map(|device| {
            let id = device["uuid"].as_str()?.parse().ok()?;
            let name = device["name"]
                .as_str()
                .unwrap_or_default()
                .chars()
                .filter(|c| {
                    !c.is_control()
                        && !matches!(*c, '\u{2028}'..='\u{202e}' | '\u{2066}'..='\u{2069}')
                })
                .take(100)
                .collect();
            let platform = match device["platform"].as_str() {
                Some("macos") => "macOS",
                Some("windows") => "Windows",
                Some("linux") => "Linux",
                Some("android") => "Android",
                Some("ios") => "iOS",
                _ => "",
            };
            let status = match (device["online"].as_bool(), device["status"].as_str()) {
                (Some(false), _) | (_, Some("offline")) => "offline",
                (Some(true), Some("connectable")) => "connectable",
                (Some(true), Some("notSharing")) => "notSharing",
                (Some(true), Some("viewerOnly")) => "viewerOnly",
                (Some(true), Some("needsUpgrade")) => "needsUpgrade",
                (Some(true), _) => "online",
                _ => "unknown",
            };
            Some(DeviceRow {
                id,
                name,
                platform,
                status,
            })
        })
}

pub fn account_state() -> crate::Result<()> {
    let snapshot = crate::account::Bridge::open()?.request("account.state", json!({}))?;
    if snapshot["phase"] != "loggedIn" {
        println!("logged-out");
        return Ok(());
    }
    println!("logged-in");
    for DeviceRow {
        id,
        name,
        platform,
        status,
    } in device_rows(&snapshot)
    {
        println!("{id}\t{name}\t{platform}\t{status}");
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn device_rows_validate_ids_skip_this_device_and_cannot_insert_extra_rows() {
        let id = uuid::Uuid::new_v4();
        let snapshot = json!({"devices": [
            {"uuid": id, "name": "设备\t名称\n\u{202e}", "platform": "macos\tconnectable", "status": "connectable"},
            {"uuid": uuid::Uuid::new_v4(), "name": "设备", "platform": "windows", "representedBy": id},
            {"uuid": "invalid", "name": "ignored"},
            {"uuid": uuid::Uuid::new_v4(), "name": "本机", "self": true}
        ]});
        assert_eq!(
            device_rows(&snapshot).collect::<Vec<_>>(),
            [DeviceRow {
                id,
                name: "设备名称".into(),
                platform: "",
                status: "unknown"
            }]
        );
    }

    #[test]
    fn presence_does_not_imply_permission_to_connect() {
        for (online, status, expected) in [
            (true, "connectable", "connectable"),
            (false, "connectable", "offline"),
            (true, "offline", "offline"),
            (true, "needsUpgrade", "needsUpgrade"),
            (true, "viewerOnly", "viewerOnly"),
            (true, "notSharing", "notSharing"),
            (true, "other\nconnectable", "online"),
        ] {
            let snapshot = json!({"devices": [{
                "uuid": uuid::Uuid::new_v4(), "name": "设".repeat(105), "platform": "windows",
                "status": status, "online": online
            }]});
            let row = device_rows(&snapshot).next().unwrap();
            assert_eq!(row.name.chars().count(), 100);
            assert_eq!(row.platform, "Windows");
            assert_eq!(row.status, expected);
        }
    }
}
