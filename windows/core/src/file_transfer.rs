//! Standalone file protocol shared by the host and viewer.
mod host;
mod storage;
mod viewer;

pub use host::FileTransferHost;
pub use viewer::{FileListing, FileTransferViewer};

use crate::error::{DeskError, Result};
use crate::tls::SecureStream;
use crate::wire::{self, Message, MessageKind};
use serde::{Deserialize, Serialize};
use std::sync::Arc;
use tokio::io::AsyncWriteExt;
use uuid::Uuid;

const VERSION: u32 = 1;
const MAX_REQUEST: usize = 4096;
const MAX_RESPONSE: usize = 384 * 1024;
const MAX_CHUNK: usize = 256 * 1024;
const CHUNK: usize = 128 * 1024;
const WINDOW: u32 = 2 * 1024 * 1024;
const MAX_TREE: usize = 50_000;
const MAX_DIRECTORY: usize = 10_000;
pub(crate) type Permission = Arc<dyn Fn() -> bool + Send + Sync>;

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FileEntry {
    pub name: String,
    pub path: String,
    pub kind: FileKind,
    pub size: u64,
    pub modified_at: Option<f64>,
    pub type_label: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum FileKind {
    Volume,
    Directory,
    File,
}

#[derive(Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct TreeEntry {
    relative_path: String,
    is_directory: bool,
    size: u64,
    modified_at: Option<f64>,
}

#[derive(Serialize, Deserialize)]
#[serde(rename_all = "camelCase", rename_all_fields = "camelCase")]
enum Control {
    Hello {
        client_version: u32,
        client_name: String,
        #[serde(rename = "deviceID")]
        device_id: Option<Uuid>,
    },
    Welcome {
        server_version: u32,
        host_name: String,
        platform: String,
        scope_title: String,
    },
    Rejected {
        reason: String,
    },
    ListDirectory {
        #[serde(rename = "requestID")]
        id: Uuid,
        path: String,
    },
    DirectoryListing {
        #[serde(rename = "requestID")]
        id: Uuid,
        path: String,
        display_name: String,
        parent_path: Option<String>,
        is_virtual_root: bool,
        entries: Vec<FileEntry>,
        truncated: bool,
    },
    CreateDirectory {
        #[serde(rename = "requestID")]
        id: Uuid,
        parent_path: String,
        name: String,
    },
    EnsureDirectory {
        #[serde(rename = "requestID")]
        id: Uuid,
        parent_path: String,
        name: String,
    },
    DirectoryCreated {
        #[serde(rename = "requestID")]
        id: Uuid,
        entry: FileEntry,
    },
    OperationFailed {
        #[serde(rename = "requestID")]
        id: Uuid,
        message: String,
    },
    StatTree {
        #[serde(rename = "requestID")]
        id: Uuid,
        source_path: String,
    },
    TreeManifest {
        #[serde(rename = "requestID")]
        id: Uuid,
        root_name: String,
        entries: Vec<TreeEntry>,
    },
    TreeManifestPage {
        #[serde(rename = "requestID")]
        id: Uuid,
        root_name: String,
        entries: Vec<TreeEntry>,
        #[serde(rename = "final")]
        last: bool,
    },
    UploadBegin {
        #[serde(rename = "transferID")]
        id: Uuid,
        destination_directory: String,
        relative_path: String,
        total_bytes: u64,
        modified_at: Option<f64>,
        resume_if_partial: bool,
        overwrite: bool,
    },
    UploadReady {
        #[serde(rename = "transferID")]
        id: Uuid,
        resume_offset: u64,
        window_bytes: u32,
    },
    UploadAck {
        #[serde(rename = "transferID")]
        id: Uuid,
        received_offset: u64,
    },
    UploadFinish {
        #[serde(rename = "transferID")]
        id: Uuid,
    },
    DownloadBegin {
        #[serde(rename = "transferID")]
        id: Uuid,
        source_path: String,
        resume_offset: u64,
        window_bytes: u32,
    },
    DownloadReady {
        #[serde(rename = "transferID")]
        id: Uuid,
        total_bytes: u64,
        resume_offset: u64,
        modified_at: Option<f64>,
    },
    DownloadAck {
        #[serde(rename = "transferID")]
        id: Uuid,
        received_offset: u64,
    },
    #[serde(rename = "downloadEOF")]
    DownloadEof {
        #[serde(rename = "transferID")]
        id: Uuid,
    },
    TransferStop {
        #[serde(rename = "transferID")]
        id: Uuid,
        delete_partial: bool,
    },
    TransferStopped {
        #[serde(rename = "transferID")]
        id: Uuid,
        failure: Option<String>,
    },
    DiscardUpload {
        #[serde(rename = "transferID")]
        id: Uuid,
        destination_directory: String,
        relative_path: String,
    },
    TransferCompleted {
        #[serde(rename = "transferID")]
        id: Uuid,
        final_path: String,
        bytes: u64,
    },
    TransferFailed {
        #[serde(rename = "transferID")]
        id: Uuid,
        message: String,
    },
}

impl Control {
    fn max_size(&self) -> usize {
        match self {
            Self::DirectoryListing { .. } | Self::TreeManifest { .. } | Self::TreeManifestPage { .. } => MAX_RESPONSE,
            _ => MAX_REQUEST,
        }
    }

    fn decode(message: Message, maximum: usize) -> Result<Self> {
        if message.kind != MessageKind::FileControl || message.payload.len() > maximum {
            return Err(protocol_error());
        }
        let control: Self = serde_json::from_slice(&message.payload).map_err(|_| protocol_error())?;
        if message.payload.len() > control.max_size() {
            return Err(protocol_error());
        }
        Ok(control)
    }

    async fn send(self, stream: &mut SecureStream) -> Result<()> {
        let payload = serde_json::to_vec(&self).map_err(|_| protocol_error())?;
        if payload.len() > self.max_size() {
            return Err(protocol_error());
        }
        send(stream, Message::new(MessageKind::FileControl, payload)).await
    }
}

struct DataFrame<'a> {
    id: Uuid,
    offset: u64,
    bytes: &'a [u8],
}

impl<'a> DataFrame<'a> {
    fn decode(message: &'a Message) -> Result<Self> {
        if message.kind != MessageKind::FileData || !(25..=24 + MAX_CHUNK).contains(&message.payload.len()) {
            return Err(protocol_error());
        }
        let mut reader = wire::ByteReader::new(&message.payload);
        let id = Uuid::from_slice(reader.bytes(16)?).map_err(|_| protocol_error())?;
        let offset = reader.u64()?;
        Ok(Self { id, offset, bytes: reader.bytes(reader.remaining())? })
    }

    async fn send(self, stream: &mut SecureStream) -> Result<()> {
        let mut bytes = Vec::with_capacity(24 + self.bytes.len());
        bytes.extend_from_slice(self.id.as_bytes());
        bytes.extend_from_slice(&self.offset.to_be_bytes());
        bytes.extend_from_slice(self.bytes);
        send(stream, Message::new(MessageKind::FileData, bytes)).await
    }
}

async fn send(stream: &mut SecureStream, message: Message) -> Result<()> {
    stream.write_all(&message.framed()?).await?;
    Ok(())
}

fn protocol_error() -> DeskError {
    DeskError::invalid("无效的独立文件传输消息")
}
