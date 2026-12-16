pub(super) mod history;

use super::account::{Account, Membership};
use super::account_routes::{ViewerTarget, ViewerToolsRoute};
use super::util::{failed, wide};
use history::{Entry, Journal, Mapping, Payload, State, Target};
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::file_transfer::{
    DistributionGrant, DistributionRequest, DownloadTask, FileEntry, FileKind, FileListing, FileTransferViewer, LocalFolder, TransferAction, TransferOutcome,
};
use std::ffi::OsString;
use std::future::Future;
use std::os::windows::ffi::OsStringExt;
use std::path::{Path, PathBuf};
use std::sync::{
    Arc, Mutex,
    atomic::{AtomicU8, Ordering},
};
use tokio::runtime::Handle;
use tokio::sync::{oneshot, watch};
use uuid::Uuid;
use windows::Win32::Foundation::{HWND, LPARAM, S_OK, WPARAM};
use windows::Win32::System::Com::{CLSCTX_INPROC_SERVER, CoCreateInstance, CoTaskMemFree};
use windows::Win32::UI::Controls::*;
use windows::Win32::UI::Shell::{
    FILEOPENDIALOGOPTIONS, FOS_ALLOWMULTISELECT, FOS_DONTADDTORECENT, FOS_FILEMUSTEXIST, FOS_FORCEFILESYSTEM, FOS_PATHMUSTEXIST, FOS_PICKFOLDERS,
    FileOpenDialog, IFileOpenDialog, SIGDN_FILESYSPATH,
};
use windows::Win32::UI::WindowsAndMessaging::{IDCANCEL, MB_ICONINFORMATION, MB_OK, MessageBoxW, PostMessageW, SendMessageW};
use windows::core::{HRESULT, PCWSTR, w};

const OPEN: i32 = 201;
const UP: i32 = 202;
const UPLOAD: i32 = 203;
const PREVIOUS: i32 = 204;
const NEXT: i32 = 205;
const MAP: i32 = 206;
const UNMAP: i32 = 207;
const PAUSE: i32 = 208;
const RESUME: i32 = 209;
const FIRST_ROW: i32 = 300;
const PAGE_SIZE: usize = 12;

pub(super) fn prepare(owner: HWND, runtime: &Handle, target: super::account_routes::ViewerTarget) -> Option<ViewerToolsRoute> {
    match wait(owner, runtime, w!("正在建立账号线路"), ProgressMode::Abort, move |_| async move { target.open_account_tools().await })? {
        Ok(route) => Some(route),
        Err(error) => {
            message(owner, &error.to_string());
            None
        }
    }
}

pub(super) fn open(owner: HWND, runtime: &Handle, route: ViewerToolsRoute) {
    let Some(target) = route.file_history_target() else { return };
    let Some(mut journal) = show_result(owner, Journal::open()) else { return };
    let mut requested = String::new();
    loop {
        let path = requested.clone();
        let Some(result) = run(owner, runtime, route.clone(), w!("正在读取远端文件夹"), move |mut client, _| async move { client.list(path).await })
        else {
            break;
        };
        let Some(listing) = show_result(owner, result) else { break };
        let mapped = journal.mapping(&target, &listing.path).map(Path::to_path_buf);
        match browse(owner, &listing, mapped.as_deref()) {
            Choice::Enter(folder) => requested = folder,
            Choice::Map => {
                if let Some((local, _)) = pick_folder(owner, w!("选择映射到此文件中心的本机文件夹")) {
                    journal.mappings.retain(|mapping| mapping.target != target || mapping.remote != listing.path);
                    journal.mappings.push(Mapping { target: target.clone(), remote: listing.path.clone(), local });
                    if show_result(owner, journal.save()).is_none() {
                        break;
                    }
                }
            }
            Choice::Unmap => {
                journal.mappings.retain(|mapping| mapping.target != target || mapping.remote != listing.path);
                if show_result(owner, journal.save()).is_none() {
                    break;
                }
            }
            Choice::Upload => {
                let mapping = match mapped {
                    Some(path) => {
                        let Some(folder) = show_result(owner, LocalFolder::open(&path, Arc::new(super::clipboard_storage::WindowsStorage))) else { continue };
                        Some((path, folder))
                    }
                    None => None,
                };
                let Some(source) = pick_sources(owner, false, mapping.as_ref()).pop() else { continue };
                let destination = Some(listing.path.clone());
                let target = target.clone();
                let Some(Ok(entry)) = wait(owner, runtime, w!("正在校验本机文件"), ProgressMode::Abort, move |_| async move {
                    tokio::task::spawn_blocking(move || Entry::upload(target, String::new(), &source, destination, None))
                        .await
                        .map_err(|_| DeskError::invalid("无法校验本机文件"))?
                })
                .map(|result| result.inspect_err(|error| message(owner, &error.to_string()))) else {
                    continue;
                };
                journal.tasks.push(entry);
                if show_result(owner, journal.save()).is_none() {
                    break;
                }
                let index = journal.tasks.len() - 1;
                if let Some((client, _)) = connect(owner, runtime, route.clone(), false, 0, None) {
                    let result = run_upload(owner, runtime, &route, client, &mut journal, index, false);
                    report(owner, result.map(|(_, result)| result), "上传完成");
                }
            }
            Choice::Download(entry) => {
                let folder = match mapped {
                    Some(path) => path,
                    None => {
                        let Some((path, _)) = pick_folder(owner, w!("选择接收文件的本机文件夹")) else { continue };
                        path
                    }
                };
                journal.tasks.push(Entry {
                    id: Uuid::new_v4(),
                    target: target.clone(),
                    label: String::new(),
                    folder,
                    name: entry.name,
                    destination: None,
                    mapped_destination: None,
                    batch: None,
                    payload: Payload::Download { source: entry.path, size: entry.size, modified: entry.modified_at },
                    state: State::Interrupted,
                });
                if show_result(owner, journal.save()).is_none() {
                    break;
                }
                let index = journal.tasks.len() - 1;
                if let Some((client, _)) = connect(owner, runtime, route.clone(), false, 0, None) {
                    run_download(owner, runtime, &route, client, &mut journal, index, false);
                }
            }
            Choice::Close => break,
        }
    }
}

fn show_result<T>(owner: HWND, result: Result<T>) -> Option<T> {
    match result {
        Ok(value) => Some(value),
        Err(error) => {
            message(owner, &error.to_string());
            None
        }
    }
}

fn run_upload(
    owner: HWND,
    runtime: &Handle,
    route: &ViewerToolsRoute,
    client: FileTransferViewer,
    journal: &mut Journal,
    index: usize,
    recovering: bool,
) -> Option<(FileTransferViewer, Result<TransferOutcome>)> {
    let entry = journal.tasks[index].clone();
    let source = show_result(
        owner,
        wait(owner, runtime, w!("正在复核本机文件"), ProgressMode::Abort, move |_| async move {
            tokio::task::spawn_blocking(move || entry.source()).await.map_err(|_| DeskError::invalid("无法校验本机文件"))?
        })?,
    )?;
    let result = upload(owner, runtime, route, client, source, &journal.tasks[index], recovering)?;
    save_outcome(owner, journal, index, &result.1)?;
    Some(result)
}

fn run_download(owner: HWND, runtime: &Handle, route: &ViewerToolsRoute, client: FileTransferViewer, journal: &mut Journal, index: usize, recovering: bool) {
    let entry = &journal.tasks[index];
    let Payload::Download { source, size, modified } = &entry.payload else { return };
    if recovering && !client.supports_resume() {
        return message(owner, "对端不支持带校验的恢复");
    }
    let Some(folder) = show_result(owner, entry.folder()) else { return };
    let Some(task) = show_result(owner, DownloadTask::persistent(folder, entry.name.clone(), entry.id, *size, *modified)) else { return };
    if let Some(outcome) = download(owner, runtime, route, client, task, source.clone()) {
        save_outcome(owner, journal, index, &outcome);
        report(owner, Some(outcome), "下载完成");
    }
}

fn save_outcome(owner: HWND, journal: &mut Journal, index: usize, outcome: &Result<TransferOutcome>) -> Option<()> {
    journal.tasks[index].state = match outcome {
        Ok(TransferOutcome::Completed(_)) => State::Completed,
        Ok(TransferOutcome::Cancelled) => State::Cancelled,
        _ => return Some(()),
    };
    show_result(owner, journal.save())
}

fn connect(
    owner: HWND,
    runtime: &Handle,
    route: ViewerToolsRoute,
    distribution: bool,
    count: usize,
    destination: Option<String>,
) -> Option<(FileTransferViewer, String)> {
    let heading = if distribution { w!("等待目标设备批准分发") } else { w!("正在连接文件服务") };
    match wait(owner, runtime, heading, ProgressMode::Abort, move |_| async move {
        tokio::select! {
            biased;
            () = route.closed() => Err(DeskError::invalid("账号连接已结束")),
            result = async {
                let stream = route.connect_files().await?;
                let name = super::app::computer_name();
                if distribution {
                    let mut client = FileTransferViewer::connect_distribution(stream, &name).await?;
                    let path = client.request_distribution_at(count, destination).await?;
                    Ok((client, path))
                } else {
                    Ok((FileTransferViewer::connect(stream, &name).await?, String::new()))
                }
            } => result,
        }
    })? {
        Ok(pair) => Some(pair),
        Err(error) => {
            message(owner, &error.to_string());
            None
        }
    }
}

#[derive(Clone)]
struct Source {
    file: Arc<std::fs::File>,
    name: String,
    folder: PathBuf,
}

fn upload(
    owner: HWND,
    runtime: &Handle,
    route: &ViewerToolsRoute,
    mut client: FileTransferViewer,
    source: Source,
    entry: &Entry,
    recovering: bool,
) -> Option<(FileTransferViewer, Result<TransferOutcome>)> {
    let path = entry.destination.clone()?;
    let id = entry.id;
    let distribution = entry.batch.is_some();
    if recovering && !distribution && !client.supports_resume() {
        return Some((client, Err(DeskError::invalid("对端不支持带校验的恢复"))));
    }
    let mut resume = recovering && client.supports_resume();
    loop {
        let destination = path.clone();
        let source_for_run = source.clone();
        let active = route.clone();
        let mode = ProgressMode::Transfer { pause: client.supports_resume() };
        let result = wait(owner, runtime, w!("正在上传文件"), mode, move |state| async move {
            let result = tokio::select! {
                biased;
                () = active.closed() => Err(DeskError::invalid("账号连接已结束")),
                result = async {
                    let file = tokio::fs::File::from_std(source_for_run.file.try_clone()?);
                    client.upload_task(file, source_for_run.name, destination, id, resume, |done, total| state.progress(done, total)).await
                } => result,
            };
            Ok((client, result))
        })?
        .ok()?;
        let (next_client, outcome) = result;
        client = next_client;
        match outcome {
            Ok(TransferOutcome::Paused) if action(owner, "上传已暂停", &[button(RESUME, w!("继续上传"))]) == RESUME => resume = true,
            Ok(TransferOutcome::Paused) => {
                let result = wait(owner, runtime, w!("正在清理未完成的上传"), ProgressMode::Abort, move |_| async move {
                    let result = client.discard_upload(id, path, source.name).await.map(|()| TransferOutcome::Cancelled);
                    Ok((client, result))
                });
                return result?.ok();
            }
            Err(DeskError::Network(error)) if !distribution && client.supports_resume() && route.active() => {
                drop(client);
                let retry = action(owner, &format!("上传连接中断 · {error}"), &[button(RESUME, w!("重新连接并续传"))]) == RESUME;
                let Some((next, _)) = connect(owner, runtime, route.clone(), false, 0, None) else {
                    message(owner, "无法重新连接，远端临时文件的清理状态未知。");
                    return None;
                };
                client = next;
                if retry {
                    resume = true;
                } else {
                    return wait(owner, runtime, w!("正在清理未完成的上传"), ProgressMode::Abort, move |_| async move {
                        let result = client.discard_upload(id, path, source.name).await.map(|()| TransferOutcome::Cancelled);
                        Ok((client, result))
                    })?
                    .ok();
                }
            }
            result => return Some((client, result)),
        }
    }
}

fn download(
    owner: HWND,
    runtime: &Handle,
    route: &ViewerToolsRoute,
    mut client: FileTransferViewer,
    mut task: DownloadTask,
    source: String,
) -> Option<Result<TransferOutcome>> {
    loop {
        let path = source.clone();
        let active = route.clone();
        let mode = ProgressMode::Transfer { pause: client.supports_resume() };
        let Some(Ok((next_client, next_task, result))) = wait(owner, runtime, w!("正在下载文件"), mode, move |state| async move {
            let result = tokio::select! {
                biased;
                () = active.closed() => Err(DeskError::invalid("账号连接已结束")),
                result = client.download_task(path, &mut task, |done, total| state.progress(done, total)) => result,
            };
            Ok((client, task, result))
        }) else {
            break;
        };
        match result {
            Ok(TransferOutcome::Paused) if action(owner, "下载已暂停", &[button(RESUME, w!("继续下载"))]) == RESUME => {
                (client, task) = (next_client, next_task);
            }
            Err(DeskError::Network(error)) if next_client.supports_resume() && route.active() => {
                drop(next_client);
                if action(owner, &format!("下载连接中断 · {error}"), &[button(RESUME, w!("重新连接并续传"))]) != RESUME {
                    break;
                }
                let Some((next, _)) = connect(owner, runtime, route.clone(), false, 0, None) else { break };
                (client, task) = (next, next_task);
            }
            result => {
                if matches!(result, Ok(TransferOutcome::Cancelled)) {
                    return Some(next_task.discard().map(|()| TransferOutcome::Cancelled));
                }
                return Some(result);
            }
        }
    }
    None
}

enum Choice {
    Enter(String),
    Upload,
    Map,
    Unmap,
    Download(FileEntry),
    Close,
}

fn browse(owner: HWND, listing: &FileListing, mapping: Option<&Path>) -> Choice {
    let mut page = 0;
    let title = wide(if listing.path.is_empty() { "远端文件" } else { &listing.path });
    loop {
        let start = page * PAGE_SIZE;
        let end = (start + PAGE_SIZE).min(listing.entries.len());
        let entries = &listing.entries[start..end];
        let names: Vec<_> = entries
            .iter()
            .map(|entry| {
                let name = entry.name.chars().filter(|character| !character.is_control()).take(100).collect::<String>();
                wide(&format!("{}  {name}", if entry.kind == FileKind::File { "文件" } else { "文件夹" }))
            })
            .collect();
        let rows: Vec<_> = names.iter().enumerate().map(|(index, name)| button(FIRST_ROW + index as i32, PCWSTR(name.as_ptr()))).collect();
        let mut choices = vec![button(MAP, w!("映射本机目录…"))];
        if mapping.is_some() {
            choices.push(button(UNMAP, w!("撤销本机映射")));
        }
        if !entries.is_empty() {
            choices.push(button(OPEN, w!("打开或下载")));
        }
        if listing.parent.is_some() {
            choices.push(button(UP, w!("上一级")));
        }
        if !listing.path.is_empty() {
            choices.push(button(UPLOAD, w!("上传文件")));
        }
        if page > 0 {
            choices.push(button(PREVIOUS, w!("上一页")));
        }
        if end < listing.entries.len() {
            choices.push(button(NEXT, w!("下一页")));
        }
        let details = if listing.truncated {
            w!("远端仅返回了部分项目。")
        } else if entries.is_empty() {
            w!("此文件夹为空。")
        } else {
            w!("选择文件夹或文件。")
        };
        let footer = mapping.map(|path| wide(&format!("本机映射 · {}", path.display())));
        let config = TASKDIALOGCONFIG {
            pszFooter: footer.as_ref().map_or(PCWSTR::null(), |footer| PCWSTR(footer.as_ptr())),
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: owner,
            pszWindowTitle: w!("QuietDesk · 文件传输"),
            pszMainInstruction: PCWSTR(title.as_ptr()),
            pszContent: details,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION,
            dwCommonButtons: TDCBF_CANCEL_BUTTON,
            cButtons: choices.len() as u32,
            pButtons: choices.as_ptr(),
            nDefaultButton: IDCANCEL.0,
            cRadioButtons: rows.len() as u32,
            pRadioButtons: rows.as_ptr(),
            nDefaultRadioButton: FIRST_ROW,
            ..Default::default()
        };
        let (mut selected, mut row) = (0, 0);
        if unsafe { TaskDialogIndirect(&config, Some(&mut selected), Some(&mut row), None) }.is_err() {
            return Choice::Close;
        }
        match selected {
            PREVIOUS => page -= 1,
            NEXT => page += 1,
            UP => return listing.parent.clone().map_or(Choice::Close, Choice::Enter),
            UPLOAD => return Choice::Upload,
            MAP => return Choice::Map,
            UNMAP => return Choice::Unmap,
            OPEN => {
                let Some(entry) = row.checked_sub(FIRST_ROW).and_then(|index| entries.get(index as usize)) else {
                    continue;
                };
                return if entry.kind == FileKind::File { Choice::Download(entry.clone()) } else { Choice::Enter(entry.path.clone()) };
            }
            _ => return Choice::Close,
        }
    }
}

fn button(id: i32, text: PCWSTR) -> TASKDIALOG_BUTTON {
    TASKDIALOG_BUTTON { nButtonID: id, pszButtonText: text }
}

fn pick(owner: HWND, title: PCWSTR, options: FILEOPENDIALOGOPTIONS, multiple: bool) -> Vec<PathBuf> {
    use windows::Win32::UI::Shell::IShellItem;
    fn path(item: IShellItem) -> windows::core::Result<PathBuf> {
        unsafe {
            let value = item.GetDisplayName(SIGDN_FILESYSPATH)?;
            let path = PathBuf::from(OsString::from_wide(value.as_wide()));
            CoTaskMemFree(Some(value.0.cast()));
            Ok(path)
        }
    }

    let result = unsafe {
        (|| -> windows::core::Result<Vec<PathBuf>> {
            let picker: IFileOpenDialog = CoCreateInstance(&FileOpenDialog, None, CLSCTX_INPROC_SERVER)?;
            picker.SetOptions(FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST | FOS_DONTADDTORECENT | options)?;
            picker.SetTitle(title)?;
            picker.Show(Some(owner))?;
            if multiple {
                let results = picker.GetResults()?;
                (0..results.GetCount()?).map(|index| path(results.GetItemAt(index)?)).collect()
            } else {
                Ok(vec![path(picker.GetResult()?)?])
            }
        })()
    };
    match result {
        Ok(paths) => paths,
        Err(error) if error.code().0 == 0x8007_04c7_u32 as i32 => Vec::new(),
        Err(error) => {
            message(owner, &failed("打开文件选择对话框")(error).to_string());
            Vec::new()
        }
    }
}

fn pick_folder(owner: HWND, title: PCWSTR) -> Option<(PathBuf, LocalFolder)> {
    let path = pick(owner, title, FOS_PICKFOLDERS, false).pop()?;
    match LocalFolder::open(&path, Arc::new(super::clipboard_storage::WindowsStorage)) {
        Ok(folder) => Some((path, folder)),
        Err(error) => {
            message(owner, &error.to_string());
            None
        }
    }
}

fn pick_sources(owner: HWND, multiple: bool, mapping: Option<&(PathBuf, LocalFolder)>) -> Vec<Source> {
    let mut options = FOS_FILEMUSTEXIST;
    if multiple {
        options |= FOS_ALLOWMULTISELECT;
    }
    let title = if mapping.is_some() { w!("在当前映射目录内选择文件") } else { w!("选择要发送的文件") };
    let paths = pick(owner, title, options, multiple);
    if paths.len() > 1000 {
        message(owner, "一次最多分发 1000 个文件。");
        return Vec::new();
    }
    let sources: Result<Vec<_>> = paths
        .iter()
        .map(|path| {
            let parent = path.parent().ok_or_else(|| DeskError::invalid("无效的本机目录"))?;
            let folder = match mapping {
                Some((root, folder)) if parent == root => folder.clone(),
                Some(_) => return Err(DeskError::invalid("请选择本机映射目录中的文件")),
                None => LocalFolder::open(parent, Arc::new(super::clipboard_storage::WindowsStorage))?,
            };
            let name = path.file_name().and_then(|name| name.to_str()).ok_or_else(|| DeskError::invalid("无效的本机文件名"))?;
            Ok(Source { file: Arc::new(folder.source(name)?), name: name.into(), folder: parent.to_path_buf() })
        })
        .collect();
    match sources {
        Ok(sources) => sources,
        Err(error) => {
            message(owner, &error.to_string());
            Vec::new()
        }
    }
}

#[derive(Clone, Copy)]
enum ProgressMode {
    Abort,
    Transfer { pause: bool },
}

struct Operation<T> {
    result: Mutex<Option<Result<T>>>,
    progress: Mutex<Option<(u64, u64)>>,
    action: AtomicU8,
    controlled: bool,
}

impl<T> Operation<T> {
    fn progress(&self, done: u64, total: u64) -> TransferAction {
        *self.progress.lock().unwrap() = Some((done, total));
        match self.action.load(Ordering::Acquire) {
            1 => TransferAction::Pause,
            2 => TransferAction::Cancel,
            _ => TransferAction::Continue,
        }
    }
}

fn run<T: Send + 'static, F>(
    owner: HWND,
    runtime: &Handle,
    route: ViewerToolsRoute,
    heading: PCWSTR,
    operation: impl FnOnce(FileTransferViewer, Arc<Operation<T>>) -> F + Send + 'static,
) -> Option<Result<T>>
where
    F: Future<Output = Result<T>> + Send + 'static,
{
    wait(owner, runtime, heading, ProgressMode::Abort, move |worker| async move {
        let work = async {
            let stream = route.connect_files().await?;
            let viewer = FileTransferViewer::connect(stream, "QuietDesk Windows").await?;
            operation(viewer, worker).await
        };
        tokio::select! {
            biased;
            () = route.closed() => Err(DeskError::invalid("账号连接已结束")),
            result = work => result,
        }
    })
}

fn wait<T: Send + 'static, F>(
    owner: HWND,
    runtime: &Handle,
    heading: PCWSTR,
    mode: ProgressMode,
    operation: impl FnOnce(Arc<Operation<T>>) -> F + Send + 'static,
) -> Option<Result<T>>
where
    F: Future<Output = Result<T>> + Send + 'static,
{
    let state = Arc::new(Operation {
        result: Mutex::new(None),
        progress: Mutex::new(None),
        action: AtomicU8::new(0),
        controlled: matches!(mode, ProgressMode::Transfer { .. }),
    });
    let worker = state.clone();
    let task = runtime.spawn(async move {
        let result = operation(worker.clone()).await;
        *worker.result.lock().unwrap() = Some(result);
    });
    let choices = [button(PAUSE, w!("暂停"))];
    let config = TASKDIALOGCONFIG {
        cButtons: u32::from(matches!(mode, ProgressMode::Transfer { pause: true })),
        pButtons: choices.as_ptr(),
        cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
        hwndParent: owner,
        pszWindowTitle: w!("QuietDesk · 文件传输"),
        pszMainInstruction: heading,
        dwFlags: TDF_CALLBACK_TIMER | TDF_ALLOW_DIALOG_CANCELLATION | TDF_SHOW_PROGRESS_BAR,
        dwCommonButtons: TDCBF_CANCEL_BUTTON,
        pfCallback: Some(poll::<T>),
        lpCallbackData: Arc::as_ptr(&state) as isize,
        ..Default::default()
    };
    let _ = unsafe { TaskDialogIndirect(&config, None, None, None) };
    task.abort();
    state.result.lock().unwrap().take()
}

unsafe extern "system" fn poll<T>(window: HWND, notification: TASKDIALOG_NOTIFICATIONS, selected: WPARAM, _: LPARAM, state: isize) -> HRESULT {
    let state = unsafe { &*(state as *const Operation<T>) };
    if notification == TDN_BUTTON_CLICKED && state.controlled && state.result.lock().unwrap().is_none() {
        state.action.store(if selected.0 == PAUSE as usize { 1 } else { 2 }, Ordering::Release);
        return HRESULT(1);
    }
    if notification == TDN_TIMER {
        if state.result.lock().unwrap().is_some() {
            let _ = unsafe { PostMessageW(Some(window), TDM_CLICK_BUTTON.0 as u32, WPARAM(IDCANCEL.0 as usize), LPARAM(0)) };
        } else if let Some((done, total)) = *state.progress.lock().unwrap() {
            let percent = if total == 0 { 0 } else { (u128::from(done) * 100 / u128::from(total)) as usize };
            unsafe { SendMessageW(window, TDM_SET_PROGRESS_BAR_POS.0 as u32, Some(WPARAM(percent)), Some(LPARAM(0))) };
        }
    }
    S_OK
}

fn report(owner: HWND, result: Option<Result<TransferOutcome>>, success: &str) {
    match result {
        Some(Ok(TransferOutcome::Completed(bytes))) => message(owner, &format!("{success} · {bytes} 字节")),
        Some(Err(error)) => message(owner, &error.to_string()),
        _ => {}
    }
}

fn message(owner: HWND, text: &str) {
    let text = wide(text);
    unsafe { MessageBoxW(Some(owner), PCWSTR(text.as_ptr()), w!("QuietDesk · 文件传输"), MB_OK | MB_ICONINFORMATION) };
}

const BROWSE: i32 = 220;
const DISTRIBUTE: i32 = 221;
const GRANTS: i32 = 222;
const ADD: i32 = 223;
const SEND: i32 = 224;
const RETRY: i32 = 225;
const REVOKE: i32 = 226;
const APPROVE: i32 = 227;
const HISTORY: i32 = 228;
const REMOVE: i32 = 229;

pub(super) enum CenterAction {
    Browse,
    Distribute,
    Grants,
    History,
    Close,
}

pub(super) fn center(owner: HWND) -> CenterAction {
    match action(
        owner,
        "文件中心",
        &[
            button(BROWSE, w!("打开所选设备的文件")),
            button(DISTRIBUTE, w!("分发到多台设备…")),
            button(GRANTS, w!("管理接收批准…")),
            button(HISTORY, w!("传输历史…")),
        ],
    ) {
        BROWSE => CenterAction::Browse,
        DISTRIBUTE => CenterAction::Distribute,
        GRANTS => CenterAction::Grants,
        HISTORY => CenterAction::History,
        _ => CenterAction::Close,
    }
}

pub(super) struct IncomingGrant {
    label: String,
    revoke: watch::Sender<()>,
}

pub(super) fn approve(owner: HWND, request: DistributionRequest, peer: Uuid, reply: oneshot::Sender<Option<DistributionGrant>>) -> Option<IncomingGrant> {
    if reply.is_closed() {
        return None;
    }
    let name = safe_label(&request.client_name);
    let details = format!("「{name}」请求分发 {} 个文件。\n来源设备 ID · {peer}", request.item_count);
    let (label, folder) = if let Some((path, folder)) = request.destination {
        let label = format!("接收文件{path}");
        if action(owner, &format!("{details}\n映射目录 · {label}"), &[button(APPROVE, w!("批准到映射目录"))]) != APPROVE {
            return None;
        }
        (label, folder)
    } else {
        if action(owner, &details, &[button(APPROVE, w!("选择接收目录并批准…"))]) != APPROVE || reply.is_closed() {
            return None;
        }
        let (path, folder) = pick_folder(owner, w!("选择此次分发的接收目录"))?;
        (path.display().to_string(), folder)
    };
    let (revoke, revoked) = watch::channel(());
    reply.send(Some(DistributionGrant { folder, revoked })).ok()?;
    Some(IncomingGrant { label: format!("「{name}」 · {peer} · {label}"), revoke })
}

/// Approves without asking: into the mapped directory, or the default received folder.
pub(super) fn approve_unattended(request: DistributionRequest, peer: Uuid, reply: oneshot::Sender<Option<DistributionGrant>>) -> Option<IncomingGrant> {
    let name = safe_label(&request.client_name);
    let (label, folder) = match request.destination {
        Some((path, folder)) => (format!("接收文件{path}"), folder),
        None => {
            let path = super::clipboard_session::storage_root().ok()?.with_file_name("Files").join("Received");
            std::fs::create_dir_all(&path).ok()?;
            let folder = LocalFolder::open(&path, Arc::new(super::clipboard_storage::WindowsStorage)).ok()?;
            (path.display().to_string(), folder)
        }
    };
    let (revoke, revoked) = watch::channel(());
    reply.send(Some(DistributionGrant { folder, revoked })).ok()?;
    Some(IncomingGrant { label: format!("「{name}」 · {peer} · {label} · 无人值守"), revoke })
}

pub(super) fn grants(owner: HWND, grants: &mut Vec<IncomingGrant>) {
    loop {
        grants.retain(|grant| grant.revoke.receiver_count() != 0);
        if grants.is_empty() {
            message(owner, "当前没有可撤销的接收批准。");
            break;
        }
        let labels: Vec<_> = grants.iter().map(|grant| grant.label.clone()).collect();
        let Some((REVOKE, index)) = select(owner, "选择要撤销的分发批准", &labels, |_, _| vec![button(REVOKE, w!("撤销选中批准"))]) else {
            break;
        };
        grants.remove(index);
    }
}

struct BatchTarget {
    selected: bool,
}

pub(super) fn distribute(
    owner: HWND,
    runtime: &Handle,
    account: Account,
    member: Membership,
    peers: &[Uuid],
    names: &[String],
    make_target: impl Fn(usize) -> super::account_routes::ViewerTarget,
) {
    if names.is_empty() {
        return message(owner, "当前账号没有可选择的其他设备。");
    }
    let sources = pick_sources(owner, true, None);
    if sources.is_empty() {
        return;
    }
    let mut targets: Vec<_> = names.iter().map(|_| BatchTarget { selected: false }).collect();
    loop {
        let count = targets.iter().filter(|target| target.selected).count();
        let labels: Vec<_> =
            names.iter().zip(&targets).map(|(name, target)| format!("{}{}", if target.selected { "已选 · " } else { "" }, safe_label(name))).collect();
        let title = format!("选择接收设备 · 已选 {count} 台");
        match select(owner, &title, &labels, |_, _| {
            let mut buttons = vec![button(ADD, w!("勾选或取消选中的设备"))];
            if count != 0 {
                buttons.push(button(SEND, w!("逐台请求批准并发送")));
            }
            buttons
        }) {
            Some((ADD, index)) => targets[index].selected = !targets[index].selected,
            Some((SEND, _)) => break,
            _ => return,
        }
    }
    let Some(mut journal) = show_result(owner, Journal::open()) else { return };
    let batch = Uuid::new_v4();
    let selections = targets
        .iter()
        .enumerate()
        .filter(|(_, target)| target.selected)
        .map(|(index, _)| (Target { member: member.clone(), peer: peers[index] }, names[index].clone()))
        .collect::<Vec<_>>();
    let mapped = selections
        .iter()
        .map(|(target, _)| {
            let mut matching =
                journal.mappings.iter().filter(|mapping| &mapping.target == target && sources.iter().all(|source| source.folder == mapping.local));
            let first = matching.next();
            first.filter(|_| matching.next().is_none()).map(|mapping| mapping.remote.clone())
        })
        .collect::<Vec<_>>();
    let Some(Ok(entries)) = wait(owner, runtime, w!("正在校验分发文件"), ProgressMode::Abort, move |_| async move {
        tokio::task::spawn_blocking(move || {
            let mut entries = Vec::new();
            for source in &sources {
                let revision = history::Revision::read(&source.file)?;
                for ((target, label), destination) in selections.iter().zip(&mapped) {
                    entries.push(Entry {
                        id: Uuid::new_v4(),
                        target: target.clone(),
                        label: label.clone(),
                        name: source.name.clone(),
                        folder: source.folder.clone(),
                        destination: None,
                        mapped_destination: destination.clone(),
                        batch: Some(batch),
                        payload: Payload::Upload { revision: revision.clone() },
                        state: State::Interrupted,
                    });
                }
            }
            Ok(entries)
        })
        .await
        .map_err(|_| DeskError::invalid("无法校验本机文件"))?
    })
    .map(|result| result.inspect_err(|error| message(owner, &error.to_string()))) else {
        return;
    };
    let start = journal.tasks.len();
    journal.tasks.extend(entries);
    if show_result(owner, journal.save()).is_none() {
        return;
    }
    for (index, _) in targets.iter().enumerate().filter(|(_, target)| target.selected) {
        let indexes = (start..journal.tasks.len()).filter(|&row| journal.tasks[row].target.peer == peers[index]).collect::<Vec<_>>();
        run_batch(owner, runtime, &mut journal, &indexes, make_target(index), false);
    }
    review(owner, runtime, &account, &member, &mut journal, Some(batch));
}

fn run_batch(owner: HWND, runtime: &Handle, journal: &mut Journal, indexes: &[usize], target: ViewerTarget, recovering: bool) {
    let Some(&first) = indexes.first() else { return };
    let entry = &journal.tasks[first];
    let requested = entry.mapped_destination.clone().or_else(|| entry.destination.clone().filter(|path| path != "/"));
    let Some(route) = prepare(owner, runtime, target) else { return };
    let Some((mut client, destination)) = connect(owner, runtime, route.clone(), true, indexes.len(), requested.clone()) else { return };
    if requested.is_some_and(|path| path != destination) {
        return message(owner, "接收端批准的目录与任务记录不同");
    }
    for &index in indexes {
        journal.tasks[index].destination = Some(destination.clone());
    }
    if show_result(owner, journal.save()).is_none() {
        return;
    }
    for &index in indexes {
        let Some((next, result)) = run_upload(owner, runtime, &route, client, journal, index, recovering) else { return };
        client = next;
        match result {
            Ok(TransferOutcome::Completed(_)) => {}
            Ok(_) => return,
            Err(error) => return message(owner, &error.to_string()),
        }
    }
}

pub(super) fn show_history(owner: HWND, runtime: &Handle, account: &Account, member: &Membership) {
    let Some(mut journal) = show_result(owner, Journal::open()) else { return };
    review(owner, runtime, account, member, &mut journal, None);
}

fn review(owner: HWND, runtime: &Handle, account: &Account, member: &Membership, journal: &mut Journal, batch: Option<Uuid>) {
    loop {
        if account.snapshot().and_then(|state| state.membership()).as_ref() != Some(member) {
            return;
        }
        let rows = journal
            .tasks
            .iter()
            .enumerate()
            .filter(|(_, entry)| &entry.target.member == member && batch.is_none_or(|id| entry.batch == Some(id)))
            .map(|(index, _)| index)
            .collect::<Vec<_>>();
        let labels = rows
            .iter()
            .map(|&index| {
                let entry = &journal.tasks[index];
                let state = match entry.state {
                    State::Interrupted => "已中断 · 待复核",
                    State::Completed => "已完成",
                    State::Cancelled => "已取消",
                };
                let device = account
                    .snapshot()
                    .and_then(|state| state.devices.iter().find(|peer| peer.device.uuid == entry.target.peer).map(|peer| peer.device.name.clone()))
                    .unwrap_or_else(|| entry.label.clone());
                format!("{} · {} · {}", safe_label(&entry.name), safe_label(&device), state)
            })
            .collect::<Vec<_>>();
        if labels.is_empty() {
            return message(owner, "没有传输历史");
        }
        let Some((choice, row)) = select(owner, "文件传输历史", &labels, |start, end| {
            let mut buttons = vec![button(REMOVE, w!("移除所选记录"))];
            if rows[start..end].iter().any(|&index| journal.tasks[index].state == State::Interrupted) {
                buttons.push(button(RETRY, w!("复核并继续所选任务")));
            }
            buttons
        }) else {
            return;
        };
        let index = rows[row];
        let entry = &journal.tasks[index];
        if choice == REMOVE {
            if let Payload::Download { size, modified, .. } = &entry.payload
                && entry.state == State::Interrupted
            {
                let cleanup = entry.folder().and_then(|folder| DownloadTask::persistent(folder, entry.name.clone(), entry.id, *size, *modified)?.discard());
                if show_result(owner, cleanup).is_none() {
                    continue;
                }
            }
            journal.tasks.remove(index);
            if show_result(owner, journal.save()).is_none() {
                return;
            }
        } else if choice == RETRY && entry.state == State::Interrupted {
            let peer = entry.target.peer;
            let Some(nid) = account.snapshot().and_then(|state| {
                state.devices.iter().find(|candidate| !candidate.local && candidate.device.uuid == peer).map(|candidate| candidate.device.nid)
            }) else {
                message(owner, "当前账号中找不到历史任务的目标设备");
                continue;
            };
            let target = ViewerTarget::new(account.clone(), member.clone(), nid, Some(peer), None, None);
            if let Some(batch) = entry.batch {
                let indexes = rows
                    .iter()
                    .copied()
                    .filter(|&row| {
                        let entry = &journal.tasks[row];
                        entry.batch == Some(batch) && entry.target.peer == peer && entry.state == State::Interrupted
                    })
                    .collect::<Vec<_>>();
                run_batch(owner, runtime, journal, &indexes, target, true);
            } else {
                let Some(route) = prepare(owner, runtime, target) else { continue };
                let Some((client, _)) = connect(owner, runtime, route.clone(), false, 0, None) else { continue };
                if matches!(journal.tasks[index].payload, Payload::Upload { .. }) {
                    let result = run_upload(owner, runtime, &route, client, journal, index, true);
                    report(owner, result.map(|(_, result)| result), "上传完成");
                } else {
                    run_download(owner, runtime, &route, client, journal, index, true);
                }
            }
        }
    }
}

fn safe_label(text: &str) -> String {
    text.chars().filter(|character| !character.is_control() && !matches!(character, '\u{202a}'..='\u{202e}' | '\u{2066}'..='\u{2069}')).take(160).collect()
}

fn select(owner: HWND, title: &str, labels: &[String], buttons: impl Fn(usize, usize) -> Vec<TASKDIALOG_BUTTON>) -> Option<(i32, usize)> {
    let title = wide(title);
    let mut page = 0;
    loop {
        let start = page * PAGE_SIZE;
        let end = (start + PAGE_SIZE).min(labels.len());
        let names: Vec<_> = labels[start..end].iter().map(|label| wide(label)).collect();
        let rows: Vec<_> = names.iter().enumerate().map(|(index, label)| button(FIRST_ROW + index as i32, PCWSTR(label.as_ptr()))).collect();
        let mut buttons = buttons(start, end);
        if page > 0 {
            buttons.push(button(PREVIOUS, w!("上一页")));
        }
        if end < labels.len() {
            buttons.push(button(NEXT, w!("下一页")));
        }
        let config = TASKDIALOGCONFIG {
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: owner,
            pszWindowTitle: w!("QuietDesk · 文件中心"),
            pszMainInstruction: PCWSTR(title.as_ptr()),
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION,
            dwCommonButtons: TDCBF_CANCEL_BUTTON,
            cButtons: buttons.len() as u32,
            pButtons: buttons.as_ptr(),
            nDefaultButton: IDCANCEL.0,
            cRadioButtons: rows.len() as u32,
            pRadioButtons: rows.as_ptr(),
            nDefaultRadioButton: FIRST_ROW,
            ..Default::default()
        };
        let (mut selected, mut row) = (0, 0);
        unsafe { TaskDialogIndirect(&config, Some(&mut selected), Some(&mut row), None) }.ok()?;
        match selected {
            PREVIOUS => page -= 1,
            NEXT => page += 1,
            value if value == IDCANCEL.0 => return None,
            value if rows.is_empty() => return Some((value, 0)),
            value => {
                let index = usize::try_from(row.checked_sub(FIRST_ROW)?).ok()?;
                return rows.get(index).map(|_| (value, start + index));
            }
        }
    }
}

fn action(owner: HWND, title: &str, buttons: &[TASKDIALOG_BUTTON]) -> i32 {
    select(owner, title, &[], |_, _| buttons.to_vec()).map_or(IDCANCEL.0, |(pressed, _)| pressed)
}

#[cfg(test)]
mod tests {
    use super::*;
    use windows::Win32::System::Threading::GetCurrentThreadId;
    use windows::Win32::UI::WindowsAndMessaging::{FindWindowW, GetWindowThreadProcessId};

    #[test]
    fn file_center_native_mapped_destination_publishes_verified_bytes() {
        use quietdesk_core::file_transfer::FileTransferHost;
        use quietdesk_core::pairing::PairingKey;
        use quietdesk_core::pairing_approval;
        use quietdesk_core::standalone_host::StandaloneHost;
        use quietdesk_core::tls::{self, Acceptor, CredentialScope};
        use std::fs;
        use std::time::Duration;
        use tokio::net::TcpListener;

        let root = std::env::temp_dir().join(format!("quietdesk-win-file-center-{}", Uuid::new_v4()));
        struct Fixture(PathBuf);
        impl Drop for Fixture {
            fn drop(&mut self) {
                let _ = fs::remove_dir_all(&self.0);
            }
        }
        let _fixture = Fixture(root.clone());
        let local = root.join("local");
        let received = root.join("received");
        fs::create_dir_all(&local).unwrap();
        let source = local.join("fixture.bin");
        let data = vec![0x29; 140_000];
        fs::write(&source, &data).unwrap();
        let storage = Arc::new(super::super::clipboard_storage::WindowsStorage);
        let sender = Uuid::new_v4();
        let host = FileTransferHost::new(&received, storage.clone(), "Fixture", "Windows").unwrap().with_sender_namespace(move |_| Some(sender));
        let folder = LocalFolder::open(&local, storage).unwrap();
        let runtime = tokio::runtime::Builder::new_current_thread().enable_all().build().unwrap();
        runtime.block_on(async {
            tokio::time::timeout(Duration::from_secs(20), async {
                let id = Uuid::new_v4();
                let key = PairingKey::generate().unwrap();
                let next_id = Uuid::new_v4();
                let next_key = PairingKey::generate().unwrap();
                let acceptor = Acceptor::new_trusted_scoped(id, &key, CredentialScope::Full).unwrap();
                let next_acceptor = Acceptor::new_trusted_scoped(next_id, &next_key, CredentialScope::Full).unwrap();
                let listener = TcpListener::bind(("127.0.0.1", 0)).await.unwrap();
                let port = listener.local_addr().unwrap().port();
                let server = tokio::spawn(async move {
                    let mut standalone = StandaloneHost::new(Some(host));
                    loop {
                        let (mut tcp, _) = listener.accept().await.unwrap();
                        let pairing_approval::Incoming::Trusted(credential) = pairing_approval::classify(&mut tcp).await.unwrap() else {
                            panic!("trusted fixture")
                        };
                        let selected = if credential == id {
                            &acceptor
                        } else {
                            assert_eq!(credential, next_id);
                            &next_acceptor
                        };
                        let (role, stream) = selected.accept_channel(tcp).await.unwrap();
                        standalone.accept(stream, role, credential, || true, |_| oneshot::channel().1);
                    }
                });
                let stream = tls::connect_trusted_files("127.0.0.1", port, id, &key).await.unwrap();
                let mut viewer = FileTransferViewer::connect(stream, "Native fixture").await.unwrap();
                let pause = |offset, _| if offset == 0 { TransferAction::Continue } else { TransferAction::Pause };
                let upload_id = Uuid::new_v4();
                let first = tokio::fs::File::open(&source).await.unwrap();
                assert_eq!(viewer.upload_task(first, "fixture.bin".into(), "/".into(), upload_id, false, pause).await.unwrap(), TransferOutcome::Paused);
                drop(viewer);
                let stream = tls::connect_trusted_files("127.0.0.1", port, next_id, &next_key).await.unwrap();
                let mut viewer = FileTransferViewer::connect(stream, "New authorized fixture").await.unwrap();
                let first_upload_offset = std::cell::Cell::new(None);
                let next = tokio::fs::File::open(&source).await.unwrap();
                assert_eq!(
                    viewer
                        .upload_task(next, "fixture.bin".into(), "/".into(), upload_id, true, |offset, _| {
                            if first_upload_offset.get().is_none() {
                                first_upload_offset.set(Some(offset));
                            }
                            TransferAction::Continue
                        })
                        .await
                        .unwrap(),
                    TransferOutcome::Completed(data.len() as u64)
                );
                assert!(first_upload_offset.get().is_some_and(|offset| offset > 0));
                let source_revision = viewer.list("/".into()).await.unwrap().entries.into_iter().find(|entry| entry.name == "fixture.bin").unwrap();
                let download_id = Uuid::new_v4();
                let task =
                    |folder| DownloadTask::persistent(folder, "verified.bin".into(), download_id, source_revision.size, source_revision.modified_at).unwrap();
                let mut download = task(folder.clone());
                assert_eq!(viewer.download_task("/fixture.bin".into(), &mut download, pause).await.unwrap(), TransferOutcome::Paused);
                assert!(!local.join("verified.bin").exists());
                drop(download);
                drop(viewer);
                let stream = tls::connect_trusted_files("127.0.0.1", port, id, &key).await.unwrap();
                let mut viewer = FileTransferViewer::connect(stream, "Relaunched fixture").await.unwrap();
                let mut download = task(folder);
                let first_offset = std::cell::Cell::new(None);
                let done = viewer
                    .download_task("/fixture.bin".into(), &mut download, |offset, _| {
                        if first_offset.get().is_none() {
                            first_offset.set(Some(offset));
                        }
                        TransferAction::Continue
                    })
                    .await
                    .unwrap();
                assert!(first_offset.get().is_some_and(|offset| offset > 0));
                assert_eq!(done, TransferOutcome::Completed(data.len() as u64));
                assert_eq!(fs::read(local.join("verified.bin")).unwrap(), data);
                assert_eq!(fs::read_dir(local).unwrap().count(), 2);
                server.abort();
            })
            .await
            .unwrap();
        });
    }

    #[test]
    #[ignore = "requires an isolated Win32 desktop"]
    fn file_center_native_entry_and_transfer_cancel() {
        let _com = super::super::util::Com::enter();
        let thread = unsafe { GetCurrentThreadId() };
        fn click(thread: u32, title: PCWSTR, button: i32) {
            let deadline = std::time::Instant::now() + std::time::Duration::from_secs(10);
            while std::time::Instant::now() < deadline {
                if let Ok(dialog) = unsafe { FindWindowW(PCWSTR::null(), title) }
                    && unsafe { GetWindowThreadProcessId(dialog, None) } == thread
                {
                    unsafe { PostMessageW(Some(dialog), TDM_CLICK_BUTTON.0 as u32, WPARAM(button as usize), LPARAM(0)) }.unwrap();
                    return;
                }
                std::thread::sleep(std::time::Duration::from_millis(20));
            }
            panic!("isolated file center dialog did not open");
        }
        let driver = std::thread::spawn(move || click(thread, w!("QuietDesk · 文件中心"), DISTRIBUTE));
        assert!(matches!(center(HWND::default()), CenterAction::Distribute));
        driver.join().unwrap();
        let runtime = tokio::runtime::Builder::new_current_thread().enable_all().build().unwrap();
        let handle = runtime.handle().clone();
        let (shutdown, until) = oneshot::channel::<()>();
        let worker = std::thread::spawn(move || runtime.block_on(until));
        let driver = std::thread::spawn(move || click(thread, w!("QuietDesk · 文件传输"), IDCANCEL.0));
        let result = wait(HWND::default(), &handle, w!("回环测试"), ProgressMode::Transfer { pause: true }, |state| async move {
            for _ in 0..100 {
                if state.progress(1, 2) == TransferAction::Cancel {
                    return Ok(TransferOutcome::Cancelled);
                }
                tokio::time::sleep(std::time::Duration::from_millis(50)).await;
            }
            Err(DeskError::platform("未收到取消操作"))
        });
        assert_eq!(result.unwrap().unwrap(), TransferOutcome::Cancelled);
        driver.join().unwrap();
        shutdown.send(()).unwrap();
        worker.join().unwrap().unwrap();
    }
}
