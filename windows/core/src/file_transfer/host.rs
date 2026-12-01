use super::Permission;
use super::{
    CHUNK, Control, DataFrame, FileEntry, FileKind, MAX_CHUNK, MAX_DIRECTORY, MAX_REQUEST, MAX_RESPONSE, MAX_TREE, TreeEntry, VERSION, WINDOW, protocol_error,
    storage::{self, Directory, Root},
};
use crate::clipboard::StorageBackend;
use crate::error::{DeskError, Result};
use crate::tls::SecureStream;
use crate::wire::{self, MessageKind};
use std::collections::{HashMap, VecDeque};
use std::io::{ErrorKind, SeekFrom};
use std::path::Path;
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime};
use tokio::fs::File;
use tokio::io::{AsyncReadExt, AsyncSeekExt, AsyncWriteExt};
use tokio::sync::Semaphore;
use uuid::Uuid;

const MAX_CHANNELS: usize = 16;
const COMPLETED_LIMIT: usize = 512;

pub struct FileTransferHost {
    root: Arc<Root>,
    name: String,
    platform: &'static str,
    channels: Semaphore,
    completed: Mutex<Completed>,
}

#[derive(Default)]
struct Completed {
    requests: HashMap<Uuid, UploadRequest>,
    sequence: VecDeque<Uuid>,
}

#[derive(Clone, PartialEq)]
struct UploadRequest {
    directory: String,
    path: String,
    bytes: u64,
    modified: Option<f64>,
    overwrite: bool,
}

struct Upload {
    id: Uuid,
    request: UploadRequest,
    directory: Directory,
    staging_dir: Directory,
    name: String,
    staging: String,
    final_path: String,
    file: File,
    offset: u64,
}

struct Download {
    id: Uuid,
    file: File,
    size: u64,
    sent: u64,
    acknowledged: u64,
    window: u64,
}

enum Transfer {
    Upload(Upload),
    Download(Download),
}

#[derive(Default)]
struct Session {
    transfer: Option<Transfer>,
    inactive: Option<Uuid>,
}

impl FileTransferHost {
    pub fn new(path: &Path, backend: Arc<dyn StorageBackend>, name: &str, platform: &'static str) -> Result<Self> {
        Ok(Self {
            root: Arc::new(Root::new(path, backend)?),
            name: name.chars().take(128).collect(),
            platform,
            channels: Semaphore::new(MAX_CHANNELS),
            completed: Mutex::default(),
        })
    }

    #[cfg(unix)]
    pub fn local(path: &Path, name: &str, platform: &'static str) -> Result<Self> {
        Self::new(path, Arc::new(crate::clipboard::storage::PortableStorage), name, platform)
    }

    pub(crate) async fn serve(&self, mut stream: SecureStream, permission: Permission) -> Result<()> {
        let Ok(_permit) = self.channels.try_acquire() else {
            return Control::Rejected { reason: "文件传输连接已满".into() }.send(&mut stream).await;
        };
        let hello =
            tokio::time::timeout(Duration::from_secs(10), wire::read_message_limited(&mut stream, MAX_REQUEST + 1)).await.map_err(|_| protocol_error())??;
        let Some(hello) = hello else { return Ok(()) };
        if !matches!(Control::decode(hello, MAX_REQUEST)?, Control::Hello { client_version: VERSION, ref client_name, .. } if client_name.len() <= 512) {
            return Control::Rejected { reason: "文件传输协议版本不兼容".into() }.send(&mut stream).await;
        }
        Control::Welcome {
            server_version: VERSION, host_name: self.name.clone(), platform: self.platform.into(), scope_title: "仅限接收文件目录".into()
        }
        .send(&mut stream)
        .await?;
        let mut session = Session::default();
        while let Some(message) = wire::read_message_limited(&mut stream, MAX_CHUNK + 25).await? {
            if message.kind == MessageKind::FileData {
                let frame = DataFrame::decode(&message)?;
                if let Some(Transfer::Upload(upload)) = session.transfer.as_mut()
                    && upload.id == frame.id
                {
                    let result = upload.write(frame.offset, frame.bytes).await;
                    match result {
                        Ok(()) => Control::UploadAck { id: frame.id, received_offset: upload.offset }.send(&mut stream).await?,
                        Err(error) => session.fail(frame.id, error, &mut stream).await?,
                    }
                } else if session.inactive != Some(frame.id) {
                    return Err(protocol_error());
                }
                continue;
            }
            self.receive(Control::decode(message, MAX_REQUEST)?, &mut session, &mut stream, &permission).await?;
        }
        Ok(())
    }

    async fn receive(&self, control: Control, session: &mut Session, stream: &mut SecureStream, permission: &Permission) -> Result<()> {
        let ensure = matches!(&control, Control::EnsureDirectory { .. });
        match control {
            Control::ListDirectory { id, path } => {
                let root = self.root.clone();
                let response = disk(move || list(&root, id, path)).await;
                operation(response, id, stream).await?;
            }
            Control::CreateDirectory { id, parent_path, name } | Control::EnsureDirectory { id, parent_path, name } => {
                let root = self.root.clone();
                let permission = permission.clone();
                let response = disk(move || {
                    storage::name(&name)?;
                    let path = storage::append(&parent_path, &name)?;
                    let parent = root.directory(&parent_path)?;
                    require_permission(&permission)?;
                    if ensure {
                        parent.child(&name, true).map_err(storage::disk_error)?;
                    } else {
                        parent.mkdir(&name).map_err(storage::disk_error)?;
                    }
                    let info = parent.info(&name).map_err(storage::disk_error)?;
                    Ok(Control::DirectoryCreated { id, entry: storage::entry(name, path, &info) })
                })
                .await;
                operation(response, id, stream).await?;
            }
            Control::StatTree { id, source_path } => {
                let root = self.root.clone();
                match disk(move || tree(&root, &source_path)).await {
                    Ok((name, entries)) => manifest(stream, id, name, entries).await?,
                    Err(error) => operation(Err(error), id, stream).await?,
                }
            }
            Control::UploadBegin { id, destination_directory, relative_path, total_bytes, modified_at, resume_if_partial, overwrite } => {
                let request = UploadRequest { directory: destination_directory, path: relative_path, bytes: total_bytes, modified: modified_at, overwrite };
                if let Err(error) = self.begin_upload(session, stream, id, request, resume_if_partial, permission.clone()).await {
                    session.fail(id, error, stream).await?;
                }
            }
            Control::UploadFinish { id } => {
                if session.inactive == Some(id) {
                    return Ok(());
                }
                let Some(Transfer::Upload(upload)) = session.take(id) else {
                    return session.fail(id, protocol_error(), stream).await;
                };
                let request = upload.request.clone();
                match upload.publish(permission.clone()).await {
                    Ok(path) => {
                        {
                            let mut completed = self.completed.lock().unwrap();
                            if completed.sequence.len() == COMPLETED_LIMIT
                                && let Some(oldest) = completed.sequence.pop_front()
                            {
                                completed.requests.remove(&oldest);
                            }
                            completed.sequence.push_back(id);
                            completed.requests.insert(id, request.clone());
                        }
                        session.inactive = Some(id);
                        Control::TransferCompleted { id, final_path: path, bytes: request.bytes }.send(stream).await?;
                    }
                    Err(error) => session.fail(id, error, stream).await?,
                }
            }
            Control::DownloadBegin { id, source_path, resume_offset, window_bytes } => {
                if let Err(error) = self.begin_download(session, stream, id, source_path, resume_offset, window_bytes).await {
                    session.fail(id, error, stream).await?;
                }
            }
            Control::DownloadAck { id, received_offset } => {
                if session.inactive == Some(id) {
                    return Ok(());
                }
                let result = match session.transfer.as_mut() {
                    Some(Transfer::Download(download)) if download.id == id => {
                        if (download.acknowledged..=download.sent).contains(&received_offset) {
                            download.acknowledged = received_offset;
                            download.pump(stream).await
                        } else {
                            Err(protocol_error())
                        }
                    }
                    _ => Err(protocol_error()),
                };
                match result {
                    Ok(true) => {
                        session.transfer = None;
                        session.inactive = Some(id);
                    }
                    Ok(false) => {}
                    Err(error) => session.fail(id, error, stream).await?,
                }
            }
            Control::TransferStop { id, delete_partial } => {
                let failure = match session.take(id) {
                    Some(Transfer::Upload(upload)) if delete_partial => {
                        let permission = permission.clone();
                        upload.discard(permission).await.err().map(|error| error.to_string())
                    }
                    _ => None,
                };
                session.inactive = Some(id);
                Control::TransferStopped { id, failure }.send(stream).await?;
            }
            Control::DiscardUpload { id, destination_directory, relative_path } => {
                let result = match session.require_idle() {
                    Ok(()) => {
                        let root = self.root.clone();
                        let permission = permission.clone();
                        disk(move || discard(&root, id, &destination_directory, &relative_path, &permission)).await
                    }
                    Err(error) => Err(error),
                };
                match result {
                    Ok(()) => Control::TransferStopped { id, failure: None }.send(stream).await?,
                    Err(error) => session.fail(id, error, stream).await?,
                }
            }
            _ => return Err(protocol_error()),
        }
        Ok(())
    }

    async fn begin_upload(
        &self,
        session: &mut Session,
        stream: &mut SecureStream,
        id: Uuid,
        request: UploadRequest,
        resume: bool,
        permission: Permission,
    ) -> Result<()> {
        session.require_idle()?;
        let completed = self.completed.lock().unwrap().requests.get(&id).cloned();
        if let Some(completed) = completed {
            if !resume || completed != request {
                return Err(protocol_error());
            }
            let final_path = storage::append(&request.directory, &request.path)?;
            return Control::TransferCompleted { id, final_path, bytes: request.bytes }.send(stream).await;
        }
        let root = self.root.clone();
        let mut upload = disk(move || Upload::open(&root, id, request, resume, &permission)).await?;
        upload.file.seek(SeekFrom::Start(upload.offset)).await?;
        let resume_offset = upload.offset;
        session.transfer = Some(Transfer::Upload(upload));
        session.inactive = None;
        Control::UploadReady { id, resume_offset, window_bytes: WINDOW }.send(stream).await
    }

    async fn begin_download(&self, session: &mut Session, stream: &mut SecureStream, id: Uuid, path: String, offset: u64, window: u32) -> Result<()> {
        session.require_idle()?;
        if !(1..=WINDOW).contains(&window) {
            return Err(protocol_error());
        }
        let root = self.root.clone();
        let (file, info) = disk(move || {
            let (directory, leaf) = root.item(&path)?;
            storage::read_file(&directory, leaf)
        })
        .await?;
        if offset > info.size {
            return Err(protocol_error());
        }
        let mut file = File::from_std(file);
        file.seek(SeekFrom::Start(offset)).await?;
        let mut download = Download { id, file, size: info.size, sent: offset, acknowledged: offset, window: u64::from(window) };
        Control::DownloadReady { id, total_bytes: info.size, resume_offset: offset, modified_at: info.modified_at }.send(stream).await?;
        if download.pump(stream).await? {
            session.inactive = Some(id);
        } else {
            session.transfer = Some(Transfer::Download(download));
            session.inactive = None;
        }
        Ok(())
    }
}

impl Session {
    fn require_idle(&self) -> Result<()> {
        if self.transfer.is_some() {
            return Err(DeskError::invalid("此连接已有文件正在传输"));
        }
        Ok(())
    }

    fn take(&mut self, id: Uuid) -> Option<Transfer> {
        let matches_id = match self.transfer.as_ref() {
            Some(Transfer::Upload(upload)) => upload.id == id,
            Some(Transfer::Download(download)) => download.id == id,
            None => false,
        };
        if matches_id { self.transfer.take() } else { None }
    }

    async fn fail(&mut self, id: Uuid, error: DeskError, stream: &mut SecureStream) -> Result<()> {
        self.take(id);
        self.inactive = Some(id);
        Control::TransferFailed { id, message: error.to_string() }.send(stream).await
    }
}

impl Upload {
    fn open(root: &Root, id: Uuid, request: UploadRequest, resume: bool, permission: &Permission) -> Result<Self> {
        if request.bytes > i64::MAX as u64 || request.modified.is_some_and(|date| !date.is_finite()) {
            return Err(protocol_error());
        }
        require_permission(permission)?;
        let (directory, name, final_path) = root.destination(&request.directory, &request.path, true)?;
        let name = name.to_owned();
        let staging = partial_name(id, &final_path);
        let staging_dir = root.staging.clone();
        let mut previous = existing(&staging_dir, &staging)?;
        if !resume && let Some(file) = previous.take() {
            staging_dir.remove_partial(&staging, &file).map_err(storage::disk_error)?;
        }
        let offset = previous.as_ref().map(|file| file.metadata().map(|meta| meta.len())).transpose().map_err(storage::disk_error)?.unwrap_or(0);
        if offset > request.bytes {
            return Err(protocol_error());
        }
        if directory.available().map_err(storage::disk_error)? < request.bytes - offset + 16 * 1024 * 1024 {
            return Err(DeskError::invalid("目标磁盘空间不足"));
        }
        let file = match previous {
            Some(file) => file,
            None => staging_dir.partial(&staging, true).map_err(storage::disk_error)?,
        };
        Ok(Self { id, request, directory, staging_dir, name, staging, final_path, file: File::from_std(file), offset })
    }

    async fn write(&mut self, offset: u64, bytes: &[u8]) -> Result<()> {
        if offset != self.offset || bytes.len() as u64 > self.request.bytes - self.offset {
            return Err(protocol_error());
        }
        self.file.write_all(bytes).await?;
        self.file.flush().await?;
        self.offset += bytes.len() as u64;
        Ok(())
    }

    async fn publish(self, permission: Permission) -> Result<String> {
        if self.offset != self.request.bytes {
            return Err(protocol_error());
        }
        let file = self.file.into_std().await;
        disk(move || {
            if let Some(modified) = self.request.modified {
                let time =
                    Duration::try_from_secs_f64(modified.abs())
                        .ok()
                        .and_then(|offset| {
                            if modified.is_sign_negative() { SystemTime::UNIX_EPOCH.checked_sub(offset) } else { SystemTime::UNIX_EPOCH.checked_add(offset) }
                        })
                        .ok_or_else(protocol_error)?;
                file.set_modified(time).map_err(storage::disk_error)?;
            }
            file.sync_all().map_err(storage::disk_error)?;
            require_permission(&permission)?;
            self.staging_dir.publish(&self.staging, &file, &self.directory, &self.name, self.request.overwrite).map_err(storage::disk_error)?;
            Ok(self.final_path)
        })
        .await
    }

    async fn discard(mut self, permission: Permission) -> Result<()> {
        self.file.flush().await?;
        let file = self.file.into_std().await;
        disk(move || {
            require_permission(&permission)?;
            self.staging_dir.remove_partial(&self.staging, &file).map_err(storage::disk_error)
        })
        .await
    }
}

impl Download {
    async fn pump(&mut self, stream: &mut SecureStream) -> Result<bool> {
        let available = (self.window - (self.sent - self.acknowledged)).min(self.size - self.sent);
        let mut buffer = vec![0; CHUNK.min(available as usize)];
        let mut remaining = available;
        while remaining != 0 {
            let length = buffer.len().min(remaining as usize);
            self.file.read_exact(&mut buffer[..length]).await?;
            DataFrame { id: self.id, offset: self.sent, bytes: &buffer[..length] }.send(stream).await?;
            self.sent += length as u64;
            remaining -= length as u64;
        }
        let complete = self.acknowledged == self.size;
        if complete {
            Control::DownloadEof { id: self.id }.send(stream).await?;
        }
        Ok(complete)
    }
}

async fn operation(result: Result<Control>, id: Uuid, stream: &mut SecureStream) -> Result<()> {
    result.unwrap_or_else(|error| Control::OperationFailed { id, message: error.to_string() }).send(stream).await
}

async fn disk<T: Send + 'static>(work: impl FnOnce() -> Result<T> + Send + 'static) -> Result<T> {
    tokio::task::spawn_blocking(work).await.map_err(|_| DeskError::platform("文件操作任务已停止"))?
}

fn partial_name(id: Uuid, path: &str) -> String {
    let digest = openssl::sha::sha256(path.as_bytes());
    let path_id = Uuid::from_bytes(digest[..16].try_into().expect("half of SHA-256 has sixteen bytes"));
    format!("{id}.{path_id}.qdpart")
}

fn existing(directory: &Directory, staging: &str) -> Result<Option<std::fs::File>> {
    match directory.partial(staging, false) {
        Ok(file) => Ok(Some(file)),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
        Err(error) => Err(storage::disk_error(error)),
    }
}

fn discard(root: &Root, id: Uuid, directory: &str, relative: &str, permission: &Permission) -> Result<()> {
    let (_, _, path) = root.destination(directory, relative, false)?;
    let staging = partial_name(id, &path);
    if let Some(file) = existing(&root.staging, &staging)? {
        require_permission(permission)?;
        root.staging.remove_partial(&staging, &file).map_err(storage::disk_error)?;
    }
    Ok(())
}

fn require_permission(permission: &Permission) -> Result<()> {
    if permission() { Ok(()) } else { Err(DeskError::invalid("文件连接已撤销")) }
}

fn list(root: &Root, id: Uuid, path: String) -> Result<Control> {
    let (display_name, parent_path, kind, entries, truncated) = if path.is_empty() {
        (
            "此电脑".into(),
            None,
            true,
            vec![FileEntry {
                name: "接收文件".into(), path: "/".into(), kind: FileKind::Directory, size: 0, modified_at: None, type_label: "文件夹".into()
            }],
            false,
        )
    } else {
        let directory = root.directory(&path)?;
        let display_name = path.rsplit('/').next().filter(|value| !value.is_empty()).unwrap_or("接收文件").to_owned();
        let parent = if path == "/" { "" } else { path.rsplit_once('/').map_or("/", |(parent, _)| if parent.is_empty() { "/" } else { parent }) };
        let mut remaining = MAX_RESPONSE - 2048 - path.len() * 4;
        let mut entries = Vec::new();
        let mut truncated = false;
        let mut names = directory.names(MAX_DIRECTORY + 1).map_err(storage::disk_error)?;
        names.sort_unstable();
        for child in names {
            let Ok(info) = directory.info(&child) else {
                continue;
            };
            let Ok(path) = storage::append(&path, &child) else {
                continue;
            };
            let entry = storage::entry(child, path, &info);
            let cost = serde_json::to_vec(&entry).map_err(|_| protocol_error())?.len() + 1;
            if cost > remaining || entries.len() == MAX_DIRECTORY {
                truncated = true;
                break;
            }
            remaining -= cost;
            entries.push(entry);
        }
        entries.sort_by_key(|entry| entry.kind == FileKind::File);
        (display_name, Some(parent.into()), false, entries, truncated)
    };
    Ok(Control::DirectoryListing { id, path, display_name, parent_path, is_virtual_root: kind, entries, truncated })
}

fn tree(root: &Root, path: &str) -> Result<(String, Vec<TreeEntry>)> {
    let (directory, name, display) = if path == "/" {
        (root.directory("/")?, ".", "接收文件")
    } else {
        let (directory, name) = root.item(path)?;
        (directory, name, name)
    };
    let mut pending = vec![(directory, name.to_owned(), String::new())];
    let mut entries = Vec::new();
    while let Some((directory, name, relative)) = pending.pop() {
        let info = directory.info(&name).map_err(storage::disk_error)?;
        let is_directory = info.kind == FileKind::Directory;
        if is_directory {
            let folder = directory.child(&name, false).map_err(storage::disk_error)?;
            let limit = MAX_TREE - entries.len() - pending.len();
            let mut names = folder.names(limit).map_err(storage::disk_error)?;
            if names.len() == limit {
                return Err(DeskError::invalid("文件清单超过 50000 项"));
            }
            names.sort_unstable();
            for child in names.into_iter().rev() {
                if folder.info(&child).is_err() {
                    continue;
                }
                let child_path = if relative.is_empty() { child.clone() } else { storage::append(&relative, &child)? };
                pending.push((folder.clone(), child, child_path));
            }
        }
        entries.push(TreeEntry { relative_path: relative, is_directory, size: info.size, modified_at: info.modified_at });
    }
    Ok((display.into(), entries))
}

async fn manifest(stream: &mut SecureStream, id: Uuid, root_name: String, entries: Vec<TreeEntry>) -> Result<()> {
    let mut page = Vec::new();
    let mut remaining = MAX_RESPONSE - 2048;
    for entry in entries {
        let cost = serde_json::to_vec(&entry).map_err(|_| protocol_error())?.len() + 1;
        if cost > remaining {
            Control::TreeManifestPage { id, root_name: root_name.clone(), entries: std::mem::take(&mut page), last: false }.send(stream).await?;
            remaining = MAX_RESPONSE - 2048;
        }
        remaining -= cost;
        page.push(entry);
    }
    Control::TreeManifestPage { id, root_name, entries: page, last: true }.send(stream).await
}

#[cfg(all(test, unix))]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicBool, Ordering};

    #[tokio::test]
    async fn revoking_permission_prevents_publication_of_a_staged_upload() {
        let base = std::env::temp_dir().join(format!("quietdesk-staging-{}", Uuid::new_v4()));
        struct Fixture(std::path::PathBuf);
        impl Drop for Fixture {
            fn drop(&mut self) {
                let _ = std::fs::remove_dir_all(&self.0);
            }
        }
        let _fixture = Fixture(base.clone());
        let export = base.join("export");
        let host = FileTransferHost::local(&export, "Fixture", "Test").unwrap();
        let active = Arc::new(AtomicBool::new(true));
        let flag = active.clone();
        let permission: Permission = Arc::new(move || flag.load(Ordering::Acquire));
        let request = UploadRequest { directory: "/".into(), path: "test.bin".into(), bytes: 3, modified: None, overwrite: false };
        let mut upload = Upload::open(&host.root, Uuid::new_v4(), request, false, &permission).unwrap();
        upload.write(0, b"abc").await.unwrap();
        assert_eq!(std::fs::read_dir(&export).unwrap().count(), 0);
        active.store(false, Ordering::Release);
        assert!(upload.publish(permission).await.is_err());
        assert!(!export.join("test.bin").exists());
    }
}
