use super::{CHUNK, Control, DataFrame, FileEntry, MAX_RESPONSE, VERSION, protocol_error};
use crate::error::{DeskError, Result};
use crate::tls::SecureStream;
use crate::wire::{self, Message, MessageKind};
use std::path::{Path, PathBuf};
use std::time::Duration;
use tokio::fs::{File, OpenOptions};
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use uuid::Uuid;

pub struct FileListing {
    pub path: String,
    pub parent: Option<String>,
    pub entries: Vec<FileEntry>,
    pub truncated: bool,
}

pub struct FileTransferViewer {
    stream: Option<SecureStream>,
    active_upload: Option<Uuid>,
}

impl FileTransferViewer {
    pub async fn connect(stream: SecureStream, client_name: &str) -> Result<Self> {
        let mut viewer = Self { stream: Some(stream), active_upload: None };
        Control::Hello { client_version: VERSION, client_name: client_name.chars().take(128).collect(), device_id: None }.send(viewer.stream()).await?;
        match viewer.receive().await? {
            Control::Welcome { server_version: VERSION, .. } => Ok(viewer),
            Control::Rejected { reason } => Err(DeskError::invalid(reason)),
            _ => Err(protocol_error()),
        }
    }

    pub async fn list(&mut self, path: String) -> Result<FileListing> {
        let id = Uuid::new_v4();
        Control::ListDirectory { id, path }.send(self.stream()).await?;
        match self.receive().await? {
            Control::DirectoryListing { id: reply, path, parent_path, entries, truncated, .. } if reply == id => {
                Ok(FileListing { path, parent: parent_path, entries, truncated })
            }
            _ => Err(protocol_error()),
        }
    }

    pub async fn create_directory(&mut self, parent_path: String, name: String) -> Result<FileEntry> {
        super::storage::name(&name)?;
        let id = Uuid::new_v4();
        Control::CreateDirectory { id, parent_path, name }.send(self.stream()).await?;
        match self.receive().await? {
            Control::DirectoryCreated { id: reply, entry } if reply == id => Ok(entry),
            _ => Err(protocol_error()),
        }
    }

    pub async fn upload(&mut self, source: &Path, destination_directory: String, progress: impl Fn(u64, u64)) -> Result<u64> {
        let name = source.file_name().and_then(|name| name.to_str()).ok_or_else(protocol_error)?.to_owned();
        super::storage::name(&name)?;
        let mut file = File::open(source).await?;
        let meta = file.metadata().await?;
        if !meta.is_file() || meta.len() > i64::MAX as u64 {
            return Err(protocol_error());
        }
        let total_bytes = meta.len();
        let id = Uuid::new_v4();
        self.active_upload = Some(id);
        Control::UploadBegin { id, destination_directory, relative_path: name, total_bytes, modified_at: None, resume_if_partial: false, overwrite: false }
            .send(self.stream())
            .await?;
        let window = match self.receive().await? {
            Control::UploadReady { id: reply, resume_offset: 0, window_bytes } if reply == id && (1..=super::WINDOW).contains(&window_bytes) => window_bytes,
            _ => return Err(protocol_error()),
        };
        let mut buffer = vec![0; CHUNK.min(window as usize)];
        let mut offset = 0;
        progress(offset, total_bytes);
        while offset < total_bytes {
            let length = buffer.len().min((total_bytes - offset) as usize);
            file.read_exact(&mut buffer[..length]).await?;
            DataFrame { id, offset, bytes: &buffer[..length] }.send(self.stream()).await?;
            offset += length as u64;
            match self.receive().await? {
                Control::UploadAck { id: reply, received_offset } if reply == id && received_offset == offset => progress(offset, total_bytes),
                _ => return Err(protocol_error()),
            }
        }
        Control::UploadFinish { id }.send(self.stream()).await?;
        match self.receive().await? {
            Control::TransferCompleted { id: reply, bytes, .. } if reply == id && bytes == total_bytes => {
                self.active_upload = None;
                Ok(bytes)
            }
            _ => Err(protocol_error()),
        }
    }

    pub async fn download(&mut self, source_path: String, destination: &Path, progress: impl Fn(u64, u64)) -> Result<u64> {
        let id = Uuid::new_v4();
        let staging = destination.with_file_name(format!(".{id}.qdpart"));
        let mut file = OpenOptions::new().write(true).create_new(true).open(&staging).await?;
        let mut staging = Staging(Some(staging));
        Control::DownloadBegin { id, source_path, resume_offset: 0, window_bytes: CHUNK as u32 }.send(self.stream()).await?;
        let size = match self.receive().await? {
            Control::DownloadReady { id: reply, total_bytes, resume_offset: 0, .. } if reply == id && total_bytes <= i64::MAX as u64 => total_bytes,
            _ => return Err(protocol_error()),
        };
        let mut offset = 0;
        progress(offset, size);
        loop {
            let message = self.read().await?;
            if message.kind == MessageKind::FileData {
                let frame = DataFrame::decode(&message)?;
                if frame.id != id || frame.offset != offset || frame.bytes.len() as u64 > size - offset {
                    return Err(protocol_error());
                }
                file.write_all(frame.bytes).await?;
                offset += frame.bytes.len() as u64;
                Control::DownloadAck { id, received_offset: offset }.send(self.stream()).await?;
                progress(offset, size);
                continue;
            }
            match control_reply(message)? {
                Control::DownloadEof { id: reply } if reply == id && offset == size => break,
                _ => return Err(protocol_error()),
            }
        }
        file.sync_all().await?;
        drop(file);
        let partial = staging.0.as_ref().expect("download staging file");
        #[cfg(any(target_os = "android", windows))]
        publish_download(partial, destination)?;
        #[cfg(not(any(target_os = "android", windows)))]
        {
            tokio::fs::hard_link(partial, destination).await?;
            tokio::fs::remove_file(partial).await?;
        }
        staging.0.take();
        Ok(offset)
    }

    async fn receive(&mut self) -> Result<Control> {
        control_reply(self.read().await?)
    }

    async fn read(&mut self) -> Result<Message> {
        tokio::time::timeout(Duration::from_secs(30), wire::read_message_limited(self.stream(), MAX_RESPONSE + 1))
            .await
            .map_err(|_| DeskError::Network("等待文件传输响应超时".into()))??
            .ok_or_else(|| DeskError::Network("被控端已关闭文件传输".into()))
    }

    fn stream(&mut self) -> &mut SecureStream {
        self.stream.as_mut().expect("viewer stream is available until drop")
    }
}

impl Drop for FileTransferViewer {
    fn drop(&mut self) {
        if let (Some(id), Some(mut stream), Ok(runtime)) = (self.active_upload, self.stream.take(), tokio::runtime::Handle::try_current()) {
            runtime.spawn(async move {
                let stop = Control::TransferStop { id, delete_partial: true };
                let _ = tokio::time::timeout(Duration::from_secs(1), stop.send(&mut stream)).await;
            });
        }
    }
}

#[cfg(target_os = "android")]
fn publish_download(partial: &Path, destination: &Path) -> std::io::Result<()> {
    use std::ffi::CString;
    use std::os::unix::ffi::OsStrExt;

    let partial = CString::new(partial.as_os_str().as_bytes())?;
    let destination = CString::new(destination.as_os_str().as_bytes())?;
    super::storage::rename_noreplace(libc::AT_FDCWD, &partial, libc::AT_FDCWD, &destination)
}

#[cfg(windows)]
fn publish_download(partial: &Path, destination: &Path) -> std::io::Result<()> {
    use std::os::windows::ffi::OsStrExt;
    use windows_sys::Win32::Storage::FileSystem::MoveFileExW;

    let partial: Vec<_> = partial.as_os_str().encode_wide().chain(Some(0)).collect();
    let destination: Vec<_> = destination.as_os_str().encode_wide().chain(Some(0)).collect();
    if unsafe { MoveFileExW(partial.as_ptr(), destination.as_ptr(), 0) } == 0 { Err(std::io::Error::last_os_error()) } else { Ok(()) }
}

fn control_reply(message: Message) -> Result<Control> {
    match Control::decode(message, MAX_RESPONSE)? {
        Control::OperationFailed { message, .. } | Control::TransferFailed { message, .. } => Err(DeskError::invalid(message)),
        reply => Ok(reply),
    }
}

struct Staging(Option<PathBuf>);

impl Drop for Staging {
    fn drop(&mut self) {
        if let Some(path) = &self.0 {
            let _ = std::fs::remove_file(path);
        }
    }
}
