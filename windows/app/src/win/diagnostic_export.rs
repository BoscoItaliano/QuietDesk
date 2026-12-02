use std::ffi::OsString;
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::os::windows::ffi::OsStringExt;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::Instant;

use quietdesk_core::messages::{VideoCodec, VideoStreamState};
use serde::Serialize;
use windows::Win32::Foundation::HWND;
use windows::Win32::System::Com::{CLSCTX_INPROC_SERVER, CoCreateInstance, CoTaskMemFree};
use windows::Win32::UI::Shell::{FOS_DONTADDTORECENT, FOS_FORCEFILESYSTEM, FOS_PATHMUSTEXIST, FileSaveDialog, IFileSaveDialog, SIGDN_FILESYSPATH};
use windows::Win32::UI::WindowsAndMessaging::{IDOK, MB_ICONINFORMATION, MB_OK, MB_OKCANCEL, MessageBoxW};
use windows::core::{PCWSTR, w};

use super::util::wide;

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
enum State {
    Connecting,
    Connected,
    Reconnecting,
    Ended,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
enum Failure {
    ConnectionFailed,
    Interrupted,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
pub enum ControlRoute {
    Direct,
    Relay,
    Tailnet,
}

#[derive(Default, Serialize)]
#[serde(rename_all = "camelCase")]
struct Observation {
    state: Option<State>,
    failure: Option<Failure>,
    connected_milliseconds: Option<f64>,
    first_frame_milliseconds: Option<f64>,
    round_trip_milliseconds: Option<f64>,
    control_route: Option<ControlRoute>,
    codec: Option<VideoCodec>,
    width: Option<i64>,
    height: Option<i64>,
    can_control: Option<bool>,
    live_settings: Option<bool>,
    remote_audio: Option<bool>,
}

static LATEST: Mutex<Option<Arc<Mutex<Observation>>>> = Mutex::new(None);

pub(super) struct Recording {
    started: Instant,
    observation: Arc<Mutex<Observation>>,
}

impl Recording {
    pub(super) fn begin() -> Self {
        let observation = Arc::new(Mutex::new(Observation { state: Some(State::Connecting), ..Default::default() }));
        *LATEST.lock().unwrap() = Some(observation.clone());
        Self { started: Instant::now(), observation }
    }

    pub(super) fn connected(&self, stream: VideoStreamState, control: bool, live_settings: bool, remote_audio: bool) {
        let mut value = self.observation.lock().unwrap();
        value.state = Some(State::Connected);
        value.connected_milliseconds.get_or_insert_with(|| self.elapsed());
        value.width = Some(stream.width);
        value.height = Some(stream.height);
        value.can_control = Some(control);
        value.live_settings = Some(live_settings);
        value.remote_audio = Some(remote_audio);
    }

    pub(super) fn stream(&self, stream: VideoStreamState) {
        let mut value = self.observation.lock().unwrap();
        value.width = Some(stream.width);
        value.height = Some(stream.height);
    }

    pub(super) fn frame(&self, width: usize, height: usize, codec: Option<VideoCodec>) {
        let mut value = self.observation.lock().unwrap();
        value.first_frame_milliseconds.get_or_insert_with(|| self.elapsed());
        value.codec = codec;
        value.width = Some(width as i64);
        value.height = Some(height as i64);
    }

    pub(super) fn control_route(&self, route: ControlRoute) {
        self.observation.lock().unwrap().control_route = Some(route);
    }

    pub(super) fn round_trip(&self, milliseconds: f64) {
        if milliseconds.is_finite() && milliseconds >= 0.0 {
            self.observation.lock().unwrap().round_trip_milliseconds = Some(milliseconds);
        }
    }

    pub(super) fn reconnecting(&self) {
        self.transition(State::Reconnecting, true);
    }

    pub(super) fn ended(&self, failed: bool) {
        self.transition(State::Ended, failed);
    }

    fn transition(&self, state: State, failed: bool) {
        let mut value = self.observation.lock().unwrap();
        value.state = Some(state);
        if failed && value.failure.is_none() {
            value.failure = Some(if value.connected_milliseconds.is_some() { Failure::Interrupted } else { Failure::ConnectionFailed });
        }
    }

    fn elapsed(&self) -> f64 {
        self.started.elapsed().as_secs_f64() * 1000.0
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Export<'a> {
    schema_version: u8,
    platform: &'static str,
    environment: &'static str,
    gpu_utilization: &'static str,
    #[serde(flatten)]
    observation: &'a Observation,
}

pub(super) fn preview(owner: HWND) {
    let latest = LATEST.lock().unwrap().clone();
    let report = match latest {
        Some(value) => report_json(&value.lock().unwrap()),
        None => report_json(&Observation::default()),
    };
    let Ok(report) = report else {
        message(owner, "无法生成诊断报告。");
        return;
    };
    let preview = wide(&format!("最近一次主控连接。GPU 使用率为未知。可在文件资源管理器中删除已保存的报告。\n\n{report}\n\n确定后选择保存位置。"));
    if unsafe { MessageBoxW(Some(owner), PCWSTR(preview.as_ptr()), w!("匿名诊断报告"), MB_OKCANCEL | MB_ICONINFORMATION) } != IDOK {
        return;
    }
    match destination(owner) {
        Ok(path) => match save_new(&path, report.as_bytes()) {
            Ok(()) => message(owner, "报告已保存。可在文件资源管理器中打开所选位置并删除该报告。"),
            Err(_) => message(owner, "报告未保存。请选择新文件名并检查位置的写入权限和可用空间。"),
        },
        Err(error) if error.code().0 as u32 == 0x8007_04c7 => {}
        Err(_) => message(owner, "无法打开系统文件选择器。"),
    }
}

fn report_json(observation: &Observation) -> serde_json::Result<String> {
    serde_json::to_string_pretty(&Export { schema_version: 1, platform: "windows", environment: "unknown", gpu_utilization: "unknown", observation })
}

fn destination(owner: HWND) -> windows::core::Result<PathBuf> {
    unsafe {
        let picker: IFileSaveDialog = CoCreateInstance(&FileSaveDialog, None, CLSCTX_INPROC_SERVER)?;
        picker.SetOptions(FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST | FOS_DONTADDTORECENT)?;
        picker.SetTitle(w!("保存匿名诊断报告"))?;
        picker.SetFileName(w!("QuietDesk-Diagnostics.json"))?;
        picker.SetDefaultExtension(w!("json"))?;
        picker.Show(Some(owner))?;
        let value = picker.GetResult()?.GetDisplayName(SIGDN_FILESYSPATH)?;
        let path = PathBuf::from(OsString::from_wide(value.as_wide()));
        CoTaskMemFree(Some(value.0.cast()));
        Ok(path)
    }
}

fn save_new(path: &Path, bytes: &[u8]) -> Result<(), String> {
    let staging = path.with_file_name(format!(".quietdesk-diagnostics-{}.tmp", uuid::Uuid::new_v4()));
    let mut file = OpenOptions::new().write(true).create_new(true).open(&staging).map_err(|error| error.to_string())?;
    let written = file.write_all(bytes).and_then(|_| file.sync_all());
    drop(file);
    let result = written.map_err(|error| error.to_string()).and_then(|_| super::update::move_file_atomic(&staging, path, false));
    if result.is_err() {
        let _ = fs::remove_file(&staging);
    }
    result
}

fn message(owner: HWND, text: &str) {
    unsafe { MessageBoxW(Some(owner), PCWSTR(wide(text).as_ptr()), w!("匿名诊断报告"), MB_OK | MB_ICONINFORMATION) };
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn saves_preview_bytes_and_refuses_to_replace_an_existing_report() {
        let directory = std::env::temp_dir().join(uuid::Uuid::new_v4().to_string());
        fs::create_dir(&directory).unwrap();
        let path = directory.join("diagnostics.json");
        let report = report_json(&Observation::default()).unwrap();
        assert!(save_new(&path, report.as_bytes()).is_ok());
        assert!(save_new(&path, b"changed").is_err());
        assert_eq!(fs::read(&path).unwrap(), report.as_bytes());
        assert_eq!(fs::read_dir(&directory).unwrap().count(), 1);
        fs::remove_file(path).unwrap();
        fs::remove_dir(directory).unwrap();
    }
}
