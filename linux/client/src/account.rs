use crate::{Result, version};
use quietdesk_core::account::{AccountBridge, AccountBridgeError};
use serde::Deserialize;
use serde_json::{Value, json};
use std::env;
use std::fs::{self, DirBuilder, File, OpenOptions};
use std::io::{self, BufRead, BufReader, Read, Write};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt, PermissionsExt};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::sync::Mutex;

pub struct Bridge {
    channel: Mutex<Channel>,
    _state_lock: File,
}

struct Channel {
    child: Child,
    writer: Option<ChildStdin>,
    reader: BufReader<ChildStdout>,
    next_id: u64,
}

#[derive(Deserialize)]
struct Reply {
    id: u64,
    result: Option<Value>,
    error: Option<AccountBridgeError>,
}

impl Channel {
    fn exchange(&mut self, op: &str, params: Value) -> Result<Reply> {
        let id = self.next_id;
        self.next_id += 1;
        let writer = self.writer.as_mut().expect("account channel is open");
        let mut frame = serde_json::to_vec(&json!({ "id": id, "op": op, "params": params }))?;
        frame.push(b'\n');
        writer.write_all(&frame)?;

        let mut response = Vec::new();
        self.reader
            .by_ref()
            .take(8 * 1024 * 1024)
            .read_until(b'\n', &mut response)?;
        if response.last() != Some(&b'\n') {
            return Err("Account helper closed the channel or sent an oversized response".into());
        }
        let reply: Reply = serde_json::from_slice(&response)?;
        if reply.id != id {
            return Err("Account helper response ID did not match".into());
        }
        Ok(reply)
    }
}

impl Drop for Channel {
    fn drop(&mut self) {
        drop(self.writer.take());
        let _ = self.child.wait();
    }
}

impl Bridge {
    pub fn open() -> Result<Self> {
        let dir = state_directory()?;
        DirBuilder::new().recursive(true).mode(0o700).create(&dir)?;
        let metadata = fs::symlink_metadata(&dir)?;
        if !metadata.is_dir() || metadata.permissions().mode() & 0o077 != 0 {
            return Err(format!(
                "Account state directory must be private (0700): {}",
                dir.display()
            )
            .into());
        }

        let lock = File::open(&dir)?;
        lock.try_lock().map_err(|error| {
            format!("Cannot lock account state (close other QuietDesk commands): {error}")
        })?;
        let key = storage_key(&dir)?;

        let exe = env::current_exe()?;
        let helper = exe
            .parent()
            .ok_or("Missing executable directory")?
            .join("../lib/quietdesk/quietdesk-account-bridge");
        let mut child = Command::new(&helper)
            .arg("--account")
            .arg("--state-dir")
            .arg(dir.join("kernel"))
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .map_err(|error| {
                format!(
                    "Unable to start account helper at {}: {error}",
                    helper.display()
                )
            })?;
        let channel = Channel {
            writer: child.stdin.take(),
            reader: BufReader::new(child.stdout.take().expect("account helper stdout is piped")),
            child,
            next_id: 1,
        };
        let bridge = Self {
            channel: Mutex::new(channel),
            _state_lock: lock,
        };
        bridge.request(
            "account.start",
            json!({
                "storageKey": openssl::base64::encode_block(&key),
                "foreground": true,
                "device": {
                    "name": "QuietDesk Linux",
                    "model": env::consts::ARCH,
                    "platform": "linux",
                    "appVersion": version().version,
                    "osVersion": "",
                    "caps": [],
                },
            }),
        )?;
        Ok(bridge)
    }
}

impl AccountBridge for Bridge {
    fn request(
        &self,
        operation: &str,
        params: Value,
    ) -> std::result::Result<Value, AccountBridgeError> {
        let transport = |message: String| AccountBridgeError {
            code: "bridge_transport".into(),
            message,
        };
        let reply = self
            .channel
            .lock()
            .map_err(|error| transport(error.to_string()))?
            .exchange(operation, params)
            .map_err(|error| transport(error.to_string()))?;
        if let Some(error) = reply.error {
            return Err(error);
        }
        reply
            .result
            .ok_or_else(|| transport("Account helper response had no result".into()))
    }
}

fn state_directory() -> Result<PathBuf> {
    if let Some(state) = env::var_os("XDG_STATE_HOME")
        .map(PathBuf::from)
        .filter(|path| path.is_absolute())
    {
        return Ok(state.join("quietdesk"));
    }
    let home = env::var_os("HOME")
        .map(PathBuf::from)
        .filter(|path| path.is_absolute())
        .ok_or("Set HOME or an absolute XDG_STATE_HOME to store account state")?;
    Ok(home.join(".local/state/quietdesk"))
}

fn storage_key(dir: &Path) -> Result<[u8; 32]> {
    let path = dir.join("account.key");
    let mut key = [0; 32];
    match fs::symlink_metadata(&path) {
        Ok(metadata) => {
            if !metadata.is_file()
                || metadata.permissions().mode() & 0o077 != 0
                || metadata.len() != 32
            {
                return Err("Account storage key must be a private 32-byte file".into());
            }
            File::open(path)?.read_exact(&mut key)?;
        }
        Err(error) if error.kind() == io::ErrorKind::NotFound => {
            if dir.join("kernel").exists() {
                return Err("Account storage key is missing for existing state".into());
            }
            openssl::rand::rand_bytes(&mut key)?;
            let temporary = dir.join("account.key.tmp");
            let mut file = OpenOptions::new()
                .create(true)
                .truncate(true)
                .write(true)
                .mode(0o600)
                .open(&temporary)?;
            file.write_all(&key)?;
            file.sync_all()?;
            fs::rename(temporary, path)?;
            File::open(dir)?.sync_all()?;
        }
        Err(error) => return Err(error.into()),
    }
    Ok(key)
}
