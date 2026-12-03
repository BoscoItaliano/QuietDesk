use crate::State;
use std::io::{self, Read, Write};
use std::os::windows::ffi::OsStrExt;
use std::os::windows::io::AsRawHandle;
use std::path::Path;
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::thread;
use std::time::{Duration, Instant};
use windows::Win32::Foundation::{FreeLibrary, HANDLE};
use windows::Win32::System::LibraryLoader::{FindResourceW, LOAD_LIBRARY_AS_DATAFILE, LoadLibraryExW};
use windows::Win32::System::Pipes::PeekNamedPipe;
use windows::Win32::UI::WindowsAndMessaging::AllowSetForegroundWindow;
use windows::core::{PCWSTR, w};

#[derive(Debug)]
pub enum LaunchError {
    MissingApplication,
    IncompatibleApplication,
    Spawn(io::Error),
}

/// Owns one child panel. Dropping the host closes its command pipe.
pub struct AssistanceHost {
    child: Child,
    pipes: Option<(ChildStdin, ChildStdout)>,
}

impl AssistanceHost {
    pub const CONTRACT_VERSION: u32 = 1;

    /// Use the absolute executable path from a verified portable distribution.
    /// The child stays hidden until the first present call.
    pub fn new(application: &Path) -> Result<Self, LaunchError> {
        if !application.is_absolute() || !application.is_file() {
            return Err(LaunchError::MissingApplication);
        }
        let path: Vec<_> = application.as_os_str().encode_wide().chain([0]).collect();
        // Map the executable as data to check the capability before calling its entry point.
        let compatible = unsafe {
            let module = LoadLibraryExW(PCWSTR(path.as_ptr()), None, LOAD_LIBRARY_AS_DATAFILE).map_err(|_| LaunchError::IncompatibleApplication)?;
            let resource = FindResourceW(Some(module), w!("QUIETDESK_HOST_SDK_V1"), PCWSTR(10 as *const u16));
            let _ = FreeLibrary(module);
            !resource.0.is_null()
        };
        if !compatible {
            return Err(LaunchError::IncompatibleApplication);
        }

        let mut child = Command::new(application)
            .arg("--host-sdk-v1")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .map_err(LaunchError::Spawn)?;
        let pipes = Some((child.stdin.take().expect("piped stdin"), child.stdout.take().expect("piped stdout")));
        Ok(Self { child, pipes })
    }

    /// Call in response to a user gesture. The native panel owns all consent actions.
    pub fn present(&mut self) -> State {
        if self.pipes.is_some() {
            // Windows applies foreground activation policy to the calling host.
            let _ = unsafe { AllowSetForegroundWindow(self.child.id()) };
        }
        self.exchange(b'P')
    }

    pub fn status(&mut self) -> State {
        self.exchange(b'S')
    }

    pub fn end(&mut self) -> State {
        let state = self.exchange(b'E');
        self.pipes = None;
        state
    }

    fn exchange(&mut self, command: u8) -> State {
        if let Some((input, output)) = &mut self.pipes
            && input.write_all(&[command]).is_ok()
            && let Ok(state) = read_state(output)
        {
            return state;
        }
        self.pipes = None;
        State::Closed
    }
}

fn read_state(output: &mut ChildStdout) -> io::Result<State> {
    let handle = HANDLE(output.as_raw_handle());
    let deadline = Instant::now() + Duration::from_secs(4);
    let mut reply = [0; 64];
    let mut used = 0;
    while used < reply.len() && Instant::now() < deadline {
        let mut available = 0;
        unsafe { PeekNamedPipe(handle, None, 0, None, Some(&mut available), None) }.map_err(io::Error::other)?;
        if available == 0 {
            thread::sleep(Duration::from_millis(10));
            continue;
        }
        output.read_exact(&mut reply[used..used + 1])?;
        if reply[used] == b'\n' {
            return serde_json::from_slice(&reply[..used]).map_err(io::Error::other);
        }
        used += 1;
    }
    Err(io::Error::new(io::ErrorKind::InvalidData, "Missing bounded assistance reply"))
}
