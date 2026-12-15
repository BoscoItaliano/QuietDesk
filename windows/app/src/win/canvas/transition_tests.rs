//! A native window on an isolated test desktop. The runtime stays parked.
//! Both sources are synthetic. No connection, input or clipboard is started.
use super::*;
use quietdesk_core::capabilities::{SessionCapabilities, SessionCapability};
use quietdesk_core::desktop_handoff::{Action, Approval, DisplayChange, Handoff, LocalLease, Stamp, Stop, ViewerHandoff, ViewerPhase};
use quietdesk_core::media::MediaFrameHeader;
use uuid::Uuid;
use windows::Win32::System::Ole::{OleInitialize, OleUninitialize};

struct Pair {
    host: Handoff,
    viewer: ViewerHandoff,
    caps: SessionCapabilities,
}

impl Pair {
    fn sync(&mut self) -> Stamp {
        let state = self.host.state();
        let snapshot = state.permissions.message(&self.caps).unwrap().unwrap();
        self.viewer.receive(&snapshot).unwrap();
        state.stamp
    }

    fn confirm(&mut self, observed: DisplayChange, lease: Option<LocalLease>) {
        let request = self.host.request_confirmation().unwrap();
        let ViewerPhase::Confirm(work) = self.viewer.receive(&request).unwrap() else { panic!("missing display work") };
        let reply = self.viewer.completed(work, observed).expect("paint did not match the request");
        assert!(self.host.acknowledge(&reply, || Ok(lease.expect("no lookup while clearing"))));
    }
}

fn open_pair(lease: LocalLease) -> Pair {
    let both = &[SessionCapability::SessionPermissions, SessionCapability::DesktopTransitionV1];
    let mut caps = SessionCapabilities::host(true, both);
    let mut peer = SessionCapabilities::viewer(true, both);
    let reply = caps.receive(&peer.initial_offer().unwrap().payload).unwrap().unwrap();
    peer.receive(&reply.payload).unwrap();
    let wait = Duration::from_secs(10);
    let mut host = Handoff::new(&caps, lease.approval, lease.expires, wait).unwrap();
    let viewer = ViewerHandoff::new(&peer, host.state().stamp.session_id, lease.expires, wait).unwrap();
    let mut pair = Pair { host, viewer, caps };
    pair.sync();
    pair
}

unsafe fn present(pair: &mut Pair, canvas: *mut Canvas, lease: LocalLease, stream: MediaStreamId, serial: u64) -> Stamp {
    let pending = pair.host.state().stamp;
    assert!(pair.host.attach(pending, lease, stream));
    let view = pair.sync();
    let header = MediaFrameHeader { stream, frame_id: 1, is_idr: true };
    let ticket = pair.host.enqueue(view, Action::Frame(header)).unwrap();
    let mailbox = unsafe { (*canvas).mailbox.clone() };
    assert!(pair.host.perform(
        ticket,
        || Ok(lease),
        |_| {
            *mailbox.frame.lock().unwrap() =
                Frame { stream: Some(stream), serial, width: 2, height: 2, bgra: Arc::new([serial as u8, 96, 192, 255].repeat(4)), ..Frame::default() };
            true
        }
    ));
    assert!(pair.host.committed(view, header));
    assert!(pair.viewer.committed(view, header));
    // A completed draw of the placeholder has uploaded the bitmap, but the
    // viewer has not displayed it. It must remain ineligible for a receipt.
    unsafe {
        (*canvas).displays.pending = true;
        assert!((*canvas).draw());
        assert_eq!((*canvas).uploaded_serial, Some(serial));
        assert!((*canvas).bitmap.is_some());
        assert!((*canvas).presented_serial.is_none() && (*canvas).presented_stream.is_none());
        assert!(pair.host.enqueue(view, Action::Input).is_none());
        assert!(!pair.viewer.allows_input(view, stream));
        (*canvas).displays.pending = false;
        assert!((*canvas).draw());
        assert_eq!((*canvas).presented_serial, Some(serial));
        assert_eq!((*canvas).presented_stream, Some(stream));
        assert!((*canvas).presented_at.is_some());
    }
    pair.confirm(DisplayChange::Present(header), Some(lease));
    let live = pair.sync();
    assert!(pair.viewer.allows_input(live, stream));
    live
}

#[test]
#[ignore = "requires an isolated Windows preview desktop with Direct2D"]
fn direct2d_requires_two_successful_pictures_and_a_clear_in_the_same_window() {
    assert_ne!(env!("QUIETDESK_WINDOWS_APP_ID"), "QuietDesk.Windows");
    assert_eq!(std::env::var("QUIETDESK_ISOLATED_DESKTOP_CHECK").as_deref(), Ok("1"));
    let grants = SessionPermission::VIEW | SessionPermission::INPUT;
    let approval = Approval {
        controller: Uuid::new_v4(),
        machine: Uuid::new_v4(),
        machine_version: 1,
        boot: Uuid::new_v4(),
        user: Uuid::new_v4(),
        grant: Uuid::new_v4(),
        initial_grants: grants,
        continued_grants: grants,
    };
    let old = LocalLease { approval, source: Uuid::new_v4(), expires: Instant::now() + Duration::from_secs(60) };
    let new = LocalLease { source: Uuid::new_v4(), ..old };
    let initial = MediaStreamId { session_id: Uuid::new_v4(), transport_epoch: 1, codec_epoch: 1 };
    let fresh = MediaStreamId { transport_epoch: 2, codec_epoch: 2, ..initial };
    unsafe {
        OleInitialize(None).unwrap();
        let runtime = tokio::runtime::Builder::new_current_thread().build().unwrap();
        let (_change, reconnect) = watch::channel(false);
        let viewer =
            open(runtime.handle(), HWND::default(), ViewerLaunch::ordinary(("127.0.0.1".into(), 1).into(), None, None), &Settings::default(), None, reconnect)
                .unwrap();
        let window = viewer.window;
        let canvas = GetWindowLongPtrW(window, GWLP_USERDATA) as *mut Canvas;
        assert!(!canvas.is_null());
        (*canvas).connected = true;
        let mailbox = (*canvas).mailbox.clone();
        let mut pair = open_pair(old);
        let first = present(&mut pair, canvas, old, initial, 42);
        let stale = pair.host.enqueue(first, Action::Input).unwrap();
        let pixels = Arc::downgrade(&mailbox.frame.lock().unwrap().bgra);
        assert!(pair.host.begin_change(first, || {
            *mailbox.frame.lock().unwrap() = Frame::default();
            true
        }));
        let blank = pair.sync();
        assert_eq!(pair.viewer.phase(), ViewerPhase::Clearing(blank));
        assert!(!pair.viewer.allows_input(first, initial));
        assert!(!pair.host.attach(blank, new, fresh));
        assert!(pixels.upgrade().is_none());
        assert!((*canvas).bitmap.is_some(), "the CPU release alone did not clear the window");
        (*canvas).discard_picture();
        assert!((*canvas).draw());
        assert!((*canvas).bitmap.is_none() && (*canvas).presented_at.is_none());
        assert!((*canvas).presented_stream.is_none() && (*canvas).drawn_stream.is_none());
        assert!((*canvas).uploaded_serial.is_none() && (*canvas).presented_serial.is_none());
        pair.confirm(DisplayChange::Clear, None);
        let second = present(&mut pair, canvas, new, fresh, 43);
        assert_eq!(first.session_id, second.session_id);
        assert_eq!(canvas, GetWindowLongPtrW(window, GWLP_USERDATA) as *mut Canvas);
        assert!(!pair.viewer.allows_input(first, fresh));
        assert!(!pair.viewer.allows_input(second, initial));
        assert!(!pair.host.perform(stale, || panic!("stale lookup"), |_| panic!("stale input")));
        pair.host.stop(Stop::Cancelled);
        pair.sync();
        assert_eq!(pair.viewer.phase(), ViewerPhase::Ended);
        mailbox.host_ended();
        assert!((*canvas).draw() && (*canvas).bitmap.is_none());
        DestroyWindow(window).unwrap();
        OleUninitialize();
    }
}
