//! Run one scenario per test process on an isolated Windows desktop.
use super::*;
use std::thread;
use std::time::Instant;
use window::WindowHost;
use windows::Win32::Foundation::{COLORREF, RECT};
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::w;

const QUALITY: StreamSettings = StreamSettings::new(1280, 60, 8);
static LOG: StatsLog = StatsLog(Mutex::new(Vec::new()));

struct StatsLog(Mutex<Vec<String>>);

impl log::Log for StatsLog {
    fn enabled(&self, metadata: &log::Metadata) -> bool {
        metadata.level() == log::Level::Info
    }

    fn log(&self, record: &log::Record) {
        if self.enabled(record.metadata()) {
            let line = record.args().to_string();
            if line.starts_with("host video stats ") {
                self.0.lock().unwrap().push(line);
            }
        }
    }

    fn flush(&self) {}
}

fn stats(host: Option<&WindowHost>) -> Vec<String> {
    host.map_or_else(|| LOG.0.lock().unwrap().clone(), WindowHost::stats)
}

fn paint(stop: std::sync::mpsc::Receiver<()>, ready: std::sync::mpsc::Sender<()>) {
    unsafe {
        let width = GetSystemMetrics(SM_CXVIRTUALSCREEN);
        let height = GetSystemMetrics(SM_CYVIRTUALSCREEN);
        let hwnd = CreateWindowExW(
            WS_EX_TOPMOST | WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW,
            w!("STATIC"),
            w!(""),
            WS_POPUP | WS_VISIBLE,
            GetSystemMetrics(SM_XVIRTUALSCREEN),
            GetSystemMetrics(SM_YVIRTUALSCREEN),
            width,
            height,
            None,
            None,
            None,
            None,
        )
        .unwrap();
        let rect = RECT { left: 0, top: 0, right: width, bottom: height };
        let brush = HBRUSH(GetStockObject(DC_BRUSH).0);
        let mut msg = MSG::default();
        let mut ready = Some(ready);
        let mut shade = 0;
        while matches!(stop.try_recv(), Err(std::sync::mpsc::TryRecvError::Empty)) {
            while PeekMessageW(&mut msg, None, 0, 0, PM_REMOVE).as_bool() {
                DispatchMessageW(&msg);
            }
            let dc = GetDC(Some(hwnd));
            SetDCBrushColor(dc, COLORREF(0x604020 + shade * 0x010101));
            assert_ne!(FillRect(dc, &rect, brush), 0);
            ReleaseDC(Some(hwnd), dc);
            if let Some(ready) = ready.take() {
                let _ = ready.send(());
            }
            shade = (shade + 1) % 128;
            thread::sleep(Duration::from_millis(4));
        }
        DestroyWindow(hwnd).unwrap();
    }
}

fn wait_median() -> f64 {
    let (_sender, receiver) = std::sync::mpsc::channel::<()>();
    let mut samples = [Duration::ZERO; 60];
    for sample in &mut samples {
        let start = Instant::now();
        let result = receiver.recv_timeout(Duration::from_millis(2));
        *sample = start.elapsed();
        assert_eq!(result, Err(std::sync::mpsc::RecvTimeoutError::Timeout));
    }
    samples.sort_unstable();
    (samples[29] + samples[30]).as_secs_f64() * 500.0
}

fn report(scenario: &str, lines: &[String], seconds: f64, frames: u64, active: f64, released: f64) {
    println!();
    for line in lines {
        println!("QD_CADENCE_RAW {line}");
    }
    assert!(lines.len() >= 2);
    let rows: Vec<_> =
        lines.iter().map(|line| line.split_whitespace().filter_map(|pair| pair.split_once('=')).collect::<std::collections::HashMap<_, _>>()).collect();
    let sum = |key: &str| rows.iter().map(|row| row[key].parse::<u64>().unwrap()).sum::<u64>();
    let elapsed = sum("window_ms") as f64 / 1000.0;
    let rate = |key: &str| sum(key) as f64 / elapsed;
    let mean = |value: &str, calls: &str| {
        let count = sum(calls);
        if count == 0 {
            return "na".to_owned();
        }
        let total: f64 = rows.iter().filter(|row| row[calls] != "0").map(|row| row[value].parse::<f64>().unwrap() * row[calls].parse::<f64>().unwrap()).sum();
        format!("{:.3}", total / count as f64)
    };
    let target = QUALITY.frames_per_second;
    for row in &rows {
        assert_eq!(row["target_fps"].parse::<i64>().unwrap(), target);
    }
    assert!(sum("wake_calls") > 0);
    let late = mean("wake_late_avg_ms", "wake_calls");
    let max = rows.iter().filter(|row| row["wake_calls"] != "0").map(|row| row["wake_late_max_ms"].parse::<f64>().unwrap()).fold(0.0, f64::max);
    let source = if rows.iter().all(|row| row["source"] == rows[0]["source"]) { rows[0]["source"] } else { "mixed" };
    println!(
        concat!(
            "QD_CADENCE scenario={} target_fps={} seconds={:.3} viewer_fps={:.3} host_windows={} source={} ",
            "capture_fps={:.3} changed_fps={:.3} queued_fps={:.3} wake_calls_per_s={:.3} wake_late_avg_ms={} wake_late_max_ms={:.3} ",
            "capture_avg_ms={} convert_avg_ms={} encode_avg_ms={} process_wait_2ms_p50_ms={:.3} released_wait_2ms_p50_ms={:.3}"
        ),
        scenario,
        target,
        seconds,
        frames as f64 / seconds,
        lines.len(),
        source,
        rate("capture_calls"),
        rate("changed"),
        rate("queued"),
        rate("wake_calls"),
        late,
        max,
        mean("capture_avg_ms", "capture_calls"),
        mean("convert_avg_ms", "convert_calls"),
        mean("encode_avg_ms", "encode_calls"),
        active,
        released
    );
    assert!(frames > 0);
    assert!(late.parse::<f64>().unwrap() <= 3.0, "average wake lateness: {late} ms");
    assert!(active <= 6.0, "2 ms wait median: {active} ms");
}

fn exercise(minimized: bool) {
    isolated();
    let runtime = network_runtime();
    runtime.block_on(async {
        let key = PairingKey::generate().unwrap();
        let (send, signals) = mpsc::unbounded_channel();
        let mut monitor = Monitor { signals, current: None };
        let mut child = None;
        let mut local = None;
        let port = if minimized {
            assert_eq!(std::env::var("QUIETDESK_ISOLATED_INPUT_CHECK").as_deref(), Ok("1"));
            assert_eq!(std::env::var("QUIETDESK_ISOLATED_WINDOW_CHECK").as_deref(), Ok("1"));
            let host = WindowHost::launch_profile(&key, true);
            let port = host.port;
            child = Some(host);
            port
        } else {
            log::set_logger(&LOG).unwrap();
            log::set_max_level(log::LevelFilter::Info);
            local = Some(listen_with_settings(0, key.clone(), &send, false, QUALITY));
            let Signal::Listening(port) = monitor.wait("listener", |s| matches!(s, Signal::Listening(_))).await else { unreachable!() };
            port
        };
        let (stop, rx) = std::sync::mpsc::channel();
        let (ready, started) = std::sync::mpsc::channel();
        let painter = thread::spawn(move || paint(rx, ready));
        started.recv_timeout(Duration::from_secs(5)).unwrap();
        let (commands, queue) = mpsc::unbounded_channel();
        let frame = Arc::new(Mutex::new(Frame::default()));
        let viewer = runtime.spawn(run_viewer((Ipv4Addr::LOCALHOST.to_string(), port), key, QUALITY, false, queue, frame.clone(), Arc::new(View(send))));
        monitor.wait("first picture", |s| matches!(s, Signal::Frame(_))).await;
        if let Some(host) = &mut child {
            host.minimize();
            thread::sleep(Duration::from_secs(8));
            host.assert_background();
        }
        thread::sleep(Duration::from_secs(2));
        let skip = stats(child.as_ref()).len();
        let before = frame.lock().unwrap().serial;
        let start = Instant::now();
        let active = wait_median();
        thread::sleep(Duration::from_secs(6).saturating_sub(start.elapsed()));
        let frames = frame.lock().unwrap().serial - before;
        let seconds = start.elapsed().as_secs_f64();
        let lines = stats(child.as_ref());
        drop(stop);
        painter.join().unwrap();
        commands.send(ViewerCommand::Disconnect.into()).unwrap();
        assert!(timeout(Duration::from_secs(8), viewer).await.unwrap().unwrap().local_stop);
        if let Some((host, listener)) = local {
            monitor.wait("host release", |s| matches!(s, Signal::Released)).await;
            drop(host);
            timeout(Duration::from_secs(6), listener).await.unwrap().unwrap();
        }
        if let Some(host) = child {
            host.assert_background();
            host.finish();
        }
        let released = wait_median();
        report(if minimized { "minimized_window_host" } else { "in_process" }, &lines[skip..], seconds, frames, active, released);
    });
}

#[test]
#[ignore = "requires an isolated interactive Windows preview desktop and its own test process"]
fn host_capture_keeps_the_requested_cadence() {
    exercise(false);
    assert_eq!(crate::win::timer_resolution::users(), 0);
}

#[test]
#[ignore = "requires an isolated interactive Windows preview desktop and its own test process"]
fn minimized_window_host_keeps_the_requested_cadence() {
    exercise(true);
}
