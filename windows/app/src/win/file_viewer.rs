use super::account_routes::ViewerToolsRoute;
use super::util::{failed, wide};
use quietdesk_core::clipboard::StorageBackend;
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::file_transfer::{FileEntry, FileKind, FileListing, FileTransferViewer};
use std::ffi::OsString;
use std::future::Future;
use std::os::windows::ffi::OsStringExt;
use std::path::PathBuf;
use std::sync::{Arc, Mutex};
use tokio::runtime::Handle;
use windows::Win32::Foundation::{HWND, LPARAM, S_OK, WPARAM};
use windows::Win32::System::Com::{CLSCTX_INPROC_SERVER, CoCreateInstance, CoTaskMemFree};
use windows::Win32::UI::Controls::*;
use windows::Win32::UI::Shell::{
    FOS_DONTADDTORECENT, FOS_FILEMUSTEXIST, FOS_FORCEFILESYSTEM, FOS_PATHMUSTEXIST, FOS_PICKFOLDERS, FileOpenDialog, IFileOpenDialog, SIGDN_FILESYSPATH,
};
use windows::Win32::UI::WindowsAndMessaging::{IDCANCEL, MB_ICONINFORMATION, MB_OK, MessageBoxW, PostMessageW, SendMessageW};
use windows::core::{HRESULT, PCWSTR, w};

const OPEN: i32 = 201;
const UP: i32 = 202;
const UPLOAD: i32 = 203;
const PREVIOUS: i32 = 204;
const NEXT: i32 = 205;
const FIRST_ROW: i32 = 300;
const PAGE_SIZE: usize = 12;

pub(super) fn prepare(owner: HWND, runtime: &Handle, target: super::account_routes::ViewerTarget) -> Option<ViewerToolsRoute> {
    match wait(owner, runtime, w!("正在建立账号线路"), move |_| async move { target.open_account_tools().await })? {
        Ok(route) => Some(route),
        Err(error) => {
            message(owner, &error.to_string());
            None
        }
    }
}

pub(super) fn open(owner: HWND, runtime: &Handle, route: ViewerToolsRoute) {
    let mut requested = String::new();
    loop {
        let path = requested.clone();
        let Some(result) = run(owner, runtime, route.clone(), w!("正在读取远端文件夹"), move |mut client, _| async move { client.list(path).await })
        else {
            break;
        };
        let listing = match result {
            Ok(listing) => listing,
            Err(error) => {
                message(owner, &error.to_string());
                break;
            }
        };
        match browse(owner, &listing) {
            Choice::Enter(folder) => requested = folder,
            Choice::Upload => {
                let Some(source) = local_selection(owner, false) else {
                    continue;
                };
                let path = listing.path.clone();
                let result = run(owner, runtime, route.clone(), w!("正在上传文件"), move |mut client, state| async move {
                    client.upload(&source, path, |done, total| state.progress(done, total)).await
                });
                report(owner, result, "上传完成");
            }
            Choice::Download(entry) => {
                if quietdesk_core::clipboard::validate_filename(&entry.name).is_err() {
                    message(owner, "远端文件名无法保存到此电脑。");
                    continue;
                }
                let Some(target) = local_selection(owner, true) else {
                    continue;
                };
                let destination = target.join(entry.name);
                if destination.exists() {
                    message(owner, "目标文件已存在，请选择其他文件夹。");
                    continue;
                }
                let result = run(owner, runtime, route.clone(), w!("正在下载文件"), move |mut client, state| async move {
                    client.download(entry.path, &destination, |done, total| state.progress(done, total)).await
                });
                report(owner, result, "下载完成");
            }
            Choice::Close => break,
        }
    }
}

enum Choice {
    Enter(String),
    Upload,
    Download(FileEntry),
    Close,
}

fn browse(owner: HWND, listing: &FileListing) -> Choice {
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
        let mut choices = Vec::new();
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
        let config = TASKDIALOGCONFIG {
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

fn local_selection(owner: HWND, folder: bool) -> Option<PathBuf> {
    let result = unsafe {
        (|| -> windows::core::Result<PathBuf> {
            let picker: IFileOpenDialog = CoCreateInstance(&FileOpenDialog, None, CLSCTX_INPROC_SERVER)?;
            let options = FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST | FOS_DONTADDTORECENT | if folder { FOS_PICKFOLDERS } else { FOS_FILEMUSTEXIST };
            picker.SetOptions(options)?;
            picker.SetTitle(if folder { w!("选择接收文件的本机文件夹") } else { w!("选择要上传的文件") })?;
            picker.Show(Some(owner))?;
            let value = picker.GetResult()?.GetDisplayName(SIGDN_FILESYSPATH)?;
            let result = PathBuf::from(OsString::from_wide(value.as_wide()));
            CoTaskMemFree(Some(value.0.cast()));
            Ok(result)
        })()
    };
    match result {
        Ok(path) if super::clipboard_storage::WindowsStorage.local_path(&path).is_ok() => Some(path),
        Ok(_) => {
            message(owner, "请选择本机磁盘上的文件夹或文件。");
            None
        }
        Err(error) if error.code().0 == 0x8007_04c7_u32 as i32 => None,
        Err(error) => {
            message(owner, &failed("打开文件选择对话框")(error).to_string());
            None
        }
    }
}

struct Operation<T> {
    result: Mutex<Option<Result<T>>>,
    progress: Mutex<Option<(u64, u64)>>,
}

impl<T> Operation<T> {
    fn progress(&self, done: u64, total: u64) {
        *self.progress.lock().unwrap() = Some((done, total));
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
    wait(owner, runtime, heading, move |worker| async move {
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
    operation: impl FnOnce(Arc<Operation<T>>) -> F + Send + 'static,
) -> Option<Result<T>>
where
    F: Future<Output = Result<T>> + Send + 'static,
{
    let state = Arc::new(Operation { result: Mutex::new(None), progress: Mutex::new(None) });
    let worker = state.clone();
    let task = runtime.spawn(async move {
        let result = operation(worker.clone()).await;
        *worker.result.lock().unwrap() = Some(result);
    });
    let config = TASKDIALOGCONFIG {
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

unsafe extern "system" fn poll<T>(window: HWND, notification: TASKDIALOG_NOTIFICATIONS, _: WPARAM, _: LPARAM, state: isize) -> HRESULT {
    if notification == TDN_TIMER {
        let state = unsafe { &*(state as *const Operation<T>) };
        if state.result.lock().unwrap().is_some() {
            let _ = unsafe { PostMessageW(Some(window), TDM_CLICK_BUTTON.0 as u32, WPARAM(IDCANCEL.0 as usize), LPARAM(0)) };
        } else if let Some((done, total)) = *state.progress.lock().unwrap() {
            let percent = if total == 0 { 0 } else { (u128::from(done) * 100 / u128::from(total)) as usize };
            unsafe { SendMessageW(window, TDM_SET_PROGRESS_BAR_POS.0 as u32, Some(WPARAM(percent)), Some(LPARAM(0))) };
        }
    }
    S_OK
}

fn report(owner: HWND, result: Option<Result<u64>>, success: &str) {
    match result {
        Some(Ok(bytes)) => message(owner, &format!("{success} · {bytes} 字节")),
        Some(Err(error)) => message(owner, &error.to_string()),
        None => {}
    }
}

fn message(owner: HWND, text: &str) {
    let text = wide(text);
    unsafe { MessageBoxW(Some(owner), PCWSTR(text.as_ptr()), w!("QuietDesk · 文件传输"), MB_OK | MB_ICONINFORMATION) };
}
