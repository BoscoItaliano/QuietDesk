use quietdesk_core::capabilities::{SessionCapabilities, SessionCapability};
use quietdesk_core::session_permissions::{SessionPermission as Permission, SessionPermissionBinding, SessionPermissionGate, SessionPermissionMirror};
use quietdesk_core::wire::{Message, read_message};
use std::path::PathBuf;
use std::sync::Arc;
use std::time::{Duration, Instant};
use uuid::Uuid;

fn negotiate(local: &[SessionCapability]) -> (SessionCapabilities, SessionCapabilities) {
    let mut host = SessionCapabilities::host(true, local);
    let mut viewer = SessionCapabilities::viewer(true, local);
    let reply = host.receive(&viewer.initial_offer().unwrap().payload).unwrap().unwrap();
    viewer.receive(&reply.payload).unwrap();
    (host, viewer)
}

async fn golden(name: &str, outbound: &Message) -> Message {
    let root = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../protocol/fixtures/rwp-18");
    let rust = root.join("rust").join(format!("{name}.bin"));
    if std::env::var("QUIETDESK_UPDATE_RWP18").as_deref() == Ok("1") {
        std::fs::write(&rust, outbound.framed().unwrap()).unwrap();
    }
    let rust_bytes = std::fs::read(rust).unwrap();
    let swift_bytes = std::fs::read(root.join("swift").join(format!("{name}.bin"))).unwrap();
    let own = read_message(&mut rust_bytes.as_slice()).await.unwrap().unwrap();
    let foreign = read_message(&mut swift_bytes.as_slice()).await.unwrap().unwrap();
    assert_eq!(own.kind, outbound.kind);
    assert_eq!(foreign.kind, outbound.kind);
    assert_eq!(own.read_json::<serde_json::Value>().unwrap(), outbound.read_json::<serde_json::Value>().unwrap());
    foreign
}

#[tokio::test]
async fn permissions_isolate_subject_and_session_and_cancel_late_work() {
    let (host, viewer) = negotiate(&[SessionCapability::SessionPermissions]);
    let owner =
        SessionPermissionBinding { session_id: "01020304-0506-4708-890a-0b0c0d0e0f10".parse().unwrap(), actor_id: "owner".into(), target_id: "host".into() };
    let guest = SessionPermissionBinding { session_id: Uuid::new_v4(), actor_id: "guest".into(), ..owner.clone() };
    let first = Arc::new(SessionPermissionGate::new(owner.clone(), Permission::VIEW | Permission::INPUT | Permission::FILES_TO_VIEWER, None));
    let second = SessionPermissionGate::new(guest.clone(), Permission::VIEW, None);
    assert!(second.authorize(Permission::VIEW, &owner).is_none());
    assert!(second.authorize(Permission::INPUT, &guest).is_none());
    let mut wrong_target = owner.clone();
    wrong_target.target_id = "other".into();
    assert!(first.authorize(Permission::VIEW, &wrong_target).is_none());
    let stale = first.authorize(Permission::INPUT, &owner).unwrap();
    let snapshot = golden("sessionPermissions", &first.snapshot().message(&host).unwrap().unwrap()).await;
    let mut mirror = SessionPermissionMirror::default();
    mirror.receive(&snapshot, &viewer).unwrap();
    assert_eq!(mirror.snapshot(), Some(first.snapshot()));
    assert!(first.snapshot().message(&SessionCapabilities::host(false, &[])).unwrap().is_none());
    let revoker = Arc::clone(&first);
    std::thread::spawn(move || revoker.replace(Permission::VIEW)).join().unwrap();
    assert!(first.perform(&stale, Permission::INPUT, || panic!("stale input executed")).is_none());
    let removed = mirror.receive(&first.snapshot().message(&host).unwrap().unwrap(), &viewer).unwrap();
    assert_eq!(removed, Permission::INPUT | Permission::FILES_TO_VIEWER);
    assert!(mirror.receive(&snapshot, &viewer).is_err());
    first.replace(Permission::VIEW | Permission::INPUT);
    assert!(first.perform(&stale, Permission::INPUT, || ()).is_none());
    let current = first.authorize(Permission::INPUT, &owner).unwrap();
    assert_eq!(first.perform(&current, Permission::INPUT, || "performed"), Some("performed"));
    assert!(first.perform(&current, Permission::FILES_TO_VIEWER, || ()).is_none());
    first.end();
    assert!(first.perform(&current, Permission::INPUT, || ()).is_none());
    assert!(second.authorize(Permission::VIEW, &guest).is_some());
    let expired = SessionPermissionGate::new(guest.clone(), Permission::VIEW, Some(Instant::now() - Duration::from_secs(1)));
    assert!(expired.authorize(Permission::VIEW, &guest).is_none());
}
