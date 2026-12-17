use super::*;
use quietdesk_core::media::{DecodeReceipt, MediaStreamId};
use quietdesk_core::tls::Acceptor;
use quietdesk_core::video::{FrameAssembler, VideoPacket};
use quietdesk_core::viewer::ViewerPlatform;
use quietdesk_core::wire::{Message, MessageKind, read_message};
use tokio::io::AsyncWriteExt;
use tokio::net::TcpListener;

#[test]
fn reconnect_status_matches_shared_chinese_connection_errors() {
    let error = DeskError::from(io::Error::from(io::ErrorKind::ConnectionRefused));
    let status = retry_status(RetryStatus::Deferred {
        reason: error.to_string(),
    });
    assert!(status.starts_with("窗口获得焦点后重连 · 对方拒绝连接"));
}

#[test]
fn toolbar_routes_only_enabled_local_buttons() {
    unsafe {
        assert_eq!(qd_toolbar_action_at(1120, 20, 80, 0), 2);
        assert_eq!(qd_toolbar_action_at(1120, 150, 80, 0), 0);
        assert_eq!(qd_toolbar_action_at(1120, 150, 80, 1), 3);
        assert_eq!(qd_toolbar_action_at(1120, 1060, 80, 0), 9);
        assert_eq!(qd_toolbar_action_at(1120, 1060, 130, 0), 0);
    }
}

#[test]
fn compact_bar_preserves_all_nine_actions_and_the_picture_boundary() {
    let actions = [
        (2, 0),
        (3, 1),
        (6, 1),
        (4, 2),
        (5, 2),
        (7, 4),
        (8, 8),
        (1, 0),
        (9, 0),
    ];
    let bottom = unsafe { qd_toolbar_height() };
    assert_eq!(bottom, 86);
    for width in [850, 851, 1120, 1440, 2560] {
        for (index, (action, required)) in actions.iter().copied().enumerate() {
            let x = width * (2 * index as i32 + 1) / 18;
            let at = |y, bits| unsafe { qd_toolbar_action_at(width, x, y, bits) };
            for bits in 0..16 {
                let expected = if bits & required == required {
                    action
                } else {
                    0
                };
                assert_eq!(at(64, bits), expected);
                assert_eq!(at(80, bits), expected);
            }
            for y in [0, 20, 41, bottom - 1, bottom, bottom + 1] {
                assert_eq!(at(y, 15), 0);
            }
        }
    }
}

fn red_picture(sequence: u32) -> VideoPacket {
    // Synthetic 32x24 red frame, libx264 Annex B with SEI removed.
    let bytes = [
        0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0xc0, 0x0a, 0xda, 0x25, 0xf9, 0x70, 0x11, 0x00, 0x00,
        0x03, 0x00, 0x01, 0x00, 0x00, 0x03, 0x00, 0x3c, 0x8f, 0x12, 0x26, 0xa0, 0x00, 0x00, 0x00,
        0x01, 0x68, 0xce, 0x0f, 0xc8, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x3a, 0x11, 0x8a, 0x00,
        0x02, 0x18, 0xf1, 0xc0, 0x00, 0x40, 0xf6, 0x38, 0x00, 0x08, 0x79, 0x49, 0xd7, 0x5e,
    ];
    VideoPacket::h264(
        sequence,
        FrameAssembler::default().assemble(&bytes).unwrap().unwrap(),
    )
}

fn assert_picture(view: &Shared) {
    let view = view.lock().unwrap();
    let frame = view.frame.as_ref().unwrap();
    assert_eq!((frame.width, frame.height), (32, 24));
    assert!(frame.pixels[0] > 230 && frame.pixels[1] < 20 && frame.pixels[2] < 20);
}

#[test]
fn negotiated_picture_waits_for_commit_after_real_decode() {
    let view = Arc::new(Mutex::new(View::new(0, String::new())));
    let (acks, mut receipts) = mpsc::unbounded_channel();
    let (commands, _controls) = mpsc::unbounded_channel();
    let mut platform = Platform::new(
        view.clone(),
        acks,
        commands,
        None,
        Arc::new(AtomicBool::new(false)),
    );

    let stream = MediaStreamId {
        session_id: uuid::Uuid::new_v4(),
        transport_epoch: 1,
        codec_epoch: 1,
    };
    platform.media_receiving(Some(stream));
    platform.media_video(red_picture(17), stream, true).unwrap();
    assert_eq!(
        receipts.try_recv().unwrap(),
        DecodeReceipt::Media(stream, 17)
    );
    assert!(view.lock().unwrap().frame.is_none());
    platform.media_committed(stream).unwrap();
    assert_picture(&view);
}

#[tokio::test]
async fn paired_tcp_viewer_decodes_reconnects_and_releases_the_link_on_cancel() {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    let key = PairingKey::generate().unwrap();
    let acceptor = Acceptor::new(&key).unwrap();
    let invitation =
        quietdesk_core::invitation::ConnectionInvitation::new("127.0.0.1", port, &key).unwrap();
    let destination = Destination::invitation(&invitation.text()).unwrap();
    let view = Arc::new(Mutex::new(View::new(0, String::new())));
    let (commands, controls) = mpsc::unbounded_channel();
    let fixture: serde_json::Value = serde_json::from_str(include_str!(
        "../../../../protocol/fixtures/rwp-01/swift.json"
    ))
    .unwrap();
    let hello: Vec<u8> = serde_json::from_value(fixture["legacyHello"].clone()).unwrap();

    let host = async {
        for attempt in 1..=2 {
            let (tcp, _) = listener.accept().await.unwrap();
            let mut stream = acceptor.accept(tcp).await.unwrap();
            stream.write_all(&hello).await.unwrap();
            let video = Message::new(MessageKind::Video, red_picture(attempt).encode().unwrap());
            stream.write_all(&video.framed().unwrap()).await.unwrap();
            loop {
                let message = read_message(&mut stream).await.unwrap().unwrap();
                if message.kind == MessageKind::Acknowledgement {
                    assert_eq!(message.payload, attempt.to_be_bytes());
                    break;
                }
            }
            assert_picture(&view);
            assert_eq!(view.lock().unwrap().generation, u64::from(attempt));
            if attempt == 2 {
                commands.send(ViewerCommand::Disconnect.into()).unwrap();
                while read_message(&mut stream).await.unwrap().is_some() {}
            } else {
                stream.shutdown().await.unwrap();
            }
        }
    };
    let (_, end) = tokio::time::timeout(Duration::from_secs(8), async {
        tokio::join!(
            host,
            session(destination, &view, commands.clone(), controls, None, None)
        )
    })
    .await
    .unwrap();
    assert!(end.unwrap().local_stop);
    assert!(!view.lock().unwrap().connected);
}
