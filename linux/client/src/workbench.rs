use quietdesk_core::account::AccountBridge;
use serde_json::{Value, json};
use std::ffi::{CString, c_char, c_int};
use std::os::unix::ffi::OsStrExt;

unsafe extern "C" {
    fn qd_workbench(executable: *const c_char, version: *const c_char) -> c_int;
}

pub fn open() -> crate::Result<()> {
    let executable = CString::new(std::env::current_exe()?.as_os_str().as_bytes())?;
    let version = crate::version();
    let version = CString::new(format!("{} ({})", version.version, version.build))?;
    if unsafe { qd_workbench(executable.as_ptr(), version.as_ptr()) } != 0 {
        return Err("无法打开 QuietDesk 图形工作台".into());
    }
    Ok(())
}

fn device_rows(snapshot: &Value) -> impl Iterator<Item = (uuid::Uuid, String)> + '_ {
    snapshot["devices"]
        .as_array()
        .into_iter()
        .flatten()
        // This device cannot connect to itself.
        .filter(|device| device["self"] != true)
        .filter_map(|device| {
            let id = device["uuid"].as_str()?.parse().ok()?;
            let name = device["name"]
                .as_str()
                .unwrap_or_default()
                .chars()
                .filter(|character| !character.is_control())
                .take(100)
                .collect();
            Some((id, name))
        })
}

pub fn account_state() -> crate::Result<()> {
    let snapshot = crate::account::Bridge::open()?.request("account.state", json!({}))?;
    if snapshot["phase"] != "loggedIn" {
        println!("logged-out");
        return Ok(());
    }
    println!("logged-in");
    for (id, name) in device_rows(&snapshot) {
        println!("{id}\t{name}");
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
            {"uuid": id, "name": "设备\t名称\n"},
            {"uuid": "invalid", "name": "ignored"},
            {"uuid": uuid::Uuid::new_v4(), "name": "本机", "self": true}
        ]});
        assert_eq!(
            device_rows(&snapshot).collect::<Vec<_>>(),
            [(id, "设备名称".into())]
        );
    }
}
