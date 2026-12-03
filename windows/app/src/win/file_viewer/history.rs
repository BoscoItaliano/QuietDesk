use super::{LocalFolder, Source};
use crate::win::{account::Membership, clipboard_storage::WindowsStorage};
use quietdesk_core::error::{DeskError, Result};
use serde::{Deserialize, Serialize};
use std::io::{Read, Seek, Write};
use std::os::windows::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::SystemTime;
use uuid::Uuid;

#[derive(Clone, Deserialize, PartialEq, Serialize)]
pub(in crate::win) struct Target {
    pub member: Membership,
    pub peer: Uuid,
}

#[derive(Clone, Deserialize, Serialize)]
pub(super) struct Revision {
    size: u64,
    modified: SystemTime,
    sha256: [u8; 32],
}

impl Revision {
    pub fn read(mut file: &std::fs::File) -> Result<Self> {
        let before = file.metadata()?;
        let modified = before.modified()?;
        file.rewind()?;
        let mut hash = openssl::sha::Sha256::new();
        let mut buffer = vec![0; 1024 * 1024];
        loop {
            let count = file.read(&mut buffer)?;
            if count == 0 {
                break;
            }
            hash.update(&buffer[..count]);
        }
        file.rewind()?;
        let after = file.metadata()?;
        if before.len() != after.len() || modified != after.modified()? {
            return Err(DeskError::invalid("本机源文件发生变化"));
        }
        Ok(Self { size: after.len(), modified, sha256: hash.finish() })
    }
}

#[derive(Clone, Deserialize, Serialize)]
pub(super) enum Payload {
    Upload { revision: Revision },
    Download { source: String, size: u64, modified: Option<f64> },
}

#[derive(Clone, Copy, Default, Deserialize, PartialEq, Serialize)]
pub(super) enum State {
    #[default]
    Interrupted,
    Completed,
    Cancelled,
}

#[derive(Clone, Deserialize, Serialize)]
pub(super) struct Entry {
    pub id: Uuid,
    pub target: Target,
    pub label: String,
    pub folder: PathBuf,
    pub name: String,
    pub destination: Option<String>,
    #[serde(default)]
    pub mapped_destination: Option<String>,
    pub batch: Option<Uuid>,
    pub payload: Payload,
    #[serde(default)]
    pub state: State,
}

impl Entry {
    pub fn upload(target: Target, label: String, source: &Source, destination: Option<String>, batch: Option<Uuid>) -> Result<Self> {
        Ok(Self {
            id: Uuid::new_v4(),
            target,
            label,
            folder: source.folder.clone(),
            name: source.name.clone(),
            destination,
            mapped_destination: None,
            batch,
            payload: Payload::Upload { revision: Revision::read(&source.file)? },
            state: State::Interrupted,
        })
    }

    pub fn folder(&self) -> Result<LocalFolder> {
        LocalFolder::open(&self.folder, Arc::new(WindowsStorage))
    }

    pub fn source(&self) -> Result<Source> {
        let Payload::Upload { revision } = &self.payload else { return Err(DeskError::invalid("历史任务类型无效")) };
        let file = self.folder()?.source(&self.name)?;
        let actual = Revision::read(&file)?;
        if (actual.size, actual.modified, actual.sha256) != (revision.size, revision.modified, revision.sha256) {
            return Err(DeskError::invalid("本机源文件元数据或校验值已变化"));
        }
        Ok(Source { file: Arc::new(file), name: self.name.clone(), folder: self.folder.clone() })
    }
}

#[derive(Deserialize, Serialize)]
pub(super) struct Mapping {
    pub target: Target,
    pub remote: String,
    pub local: PathBuf,
}

#[derive(Default, Deserialize, Serialize)]
pub(super) struct Journal {
    #[serde(default)]
    pub tasks: Vec<Entry>,
    #[serde(default)]
    pub mappings: Vec<Mapping>,
    #[serde(skip)]
    path: PathBuf,
    #[serde(skip)]
    _lock: Option<std::fs::File>,
}

impl Journal {
    pub fn open() -> Result<Self> {
        let directory = crate::win::settings::data_directory();
        std::fs::create_dir_all(&directory).map_err(|_| history_error())?;
        let lock = std::fs::OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(false)
            .share_mode(0)
            .open(directory.join("file-transfer-history.lock"))
            .map_err(|_| history_error())?;
        let mut journal = Self::load(directory.join("file-transfer-history.json"))?;
        journal._lock = Some(lock);
        Ok(journal)
    }

    pub fn load(path: PathBuf) -> Result<Self> {
        let mut journal = match std::fs::read(&path) {
            Ok(bytes) => serde_json::from_slice(&bytes).map_err(|_| history_error())?,
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => Self::default(),
            Err(_) => return Err(history_error()),
        };
        journal.path = path;
        Ok(journal)
    }

    pub fn save(&self) -> Result<()> {
        let write = || -> std::io::Result<()> {
            if let Some(parent) = self.path.parent() {
                std::fs::create_dir_all(parent)?;
            }
            let temporary = self.path.with_extension(format!("{}.tmp", Uuid::new_v4()));
            let publish = || -> std::io::Result<()> {
                let mut file = std::fs::OpenOptions::new().create_new(true).write(true).open(&temporary)?;
                file.write_all(&serde_json::to_vec(self)?)?;
                file.sync_all()?;
                drop(file);
                std::fs::rename(&temporary, &self.path)
            };
            let result = publish();
            if result.is_err() {
                let _ = std::fs::remove_file(temporary);
            }
            result
        };
        write().map_err(|_| history_error())
    }

    pub fn mapping(&self, target: &Target, remote: &str) -> Option<&Path> {
        self.mappings.iter().find(|mapping| &mapping.target == target && mapping.remote == remote).map(|mapping| mapping.local.as_path())
    }
}

fn history_error() -> DeskError {
    DeskError::invalid("无法读取或保存文件传输历史")
}

#[cfg(test)]
mod tests {
    use super::*;
    use quietdesk_core::file_transfer::DownloadTask;

    #[test]
    fn file_center_history_reopens_scoped_tasks_and_rejects_changed_sources() {
        let root = std::env::temp_dir().join(format!("quietdesk-file-history-{}", Uuid::new_v4()));
        std::fs::create_dir(&root).unwrap();
        let history = root.join("history.json");
        let member = |account| {
            serde_json::from_value(serde_json::json!({
                "server": "https://fixture.invalid", "account": account, "device": Uuid::nil()
            }))
            .unwrap()
        };
        let peer = Uuid::new_v4();
        let first = Target { member: member(Uuid::new_v4()), peer };
        let other = Target { member: member(Uuid::new_v4()), peer };
        let mut journal = Journal::load(history.clone()).unwrap();
        assert!(journal.tasks.is_empty());
        std::fs::write(&history, "{}").unwrap();
        journal = Journal::load(history.clone()).unwrap();
        assert!(journal.mappings.is_empty());
        let file = root.join("fixture.bin");
        std::fs::write(&file, b"original").unwrap();
        let folder = LocalFolder::open(&root, Arc::new(WindowsStorage)).unwrap();
        let source = Source { file: Arc::new(folder.source("fixture.bin").unwrap()), name: "fixture.bin".into(), folder: root.clone() };
        let entry = Entry::upload(first.clone(), "fixture".into(), &source, Some("/export".into()), None).unwrap();
        drop(source);
        journal.tasks.push(entry);
        journal.mappings.push(Mapping { target: first.clone(), remote: "/export".into(), local: root.clone() });
        journal.save().unwrap();
        drop(journal);
        let mut journal = Journal::load(history.clone()).unwrap();
        let entry = &journal.tasks[0];
        assert!(entry.state == State::Interrupted);
        assert_eq!(journal.mapping(&first, "/export"), Some(root.as_path()));
        assert_eq!(journal.mapping(&other, "/export"), None);
        assert!(entry.source().is_ok());
        std::fs::write(&file, b"modified").unwrap();
        assert!(entry.source().is_err());
        let id = Uuid::new_v4();
        let partial = root.join(format!(".{id}.qdpart"));
        std::fs::write(&partial, b"partial").unwrap();
        let task = DownloadTask::persistent(folder.clone(), "download.bin".into(), id, 12, None).unwrap();
        drop(task);
        assert!(partial.exists());
        let task = DownloadTask::persistent(folder, "download.bin".into(), id, 12, None).unwrap();
        task.discard().unwrap();
        drop(task);
        assert!(!partial.exists());
        journal.tasks.clear();
        journal.save().unwrap();
        assert!(Journal::load(history).unwrap().tasks.is_empty());
        std::fs::remove_dir_all(root).unwrap();
    }
}
