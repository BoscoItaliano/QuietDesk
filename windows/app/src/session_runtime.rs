//! A single process-wide I/O pool for hosts, viewers and helper connections.
//! Capture, input, UI and Media Foundation remain on their owning threads.
use std::sync::OnceLock;
use tokio::runtime::{Builder, Handle, Runtime};

pub fn network_runtime() -> Handle {
    static NETWORK: OnceLock<Runtime> = OnceLock::new();
    NETWORK
        .get_or_init(|| {
            // A synchronous OS call while handling an incoming session must not
            // hold up the viewer's control channel or its reconnect deadlines.
            let threads = std::thread::available_parallelism().map_or(2, usize::from).clamp(2, 4);
            Builder::new_multi_thread().worker_threads(threads).thread_name("quietdesk-io").enable_all().build().expect("the QuietDesk I/O runtime starts")
        })
        .handle()
        .clone()
}

#[cfg(test)]
mod tests {
    use super::network_runtime;
    use std::sync::mpsc;
    use std::time::Duration;

    #[test]
    fn concurrent_callers_share_the_same_io_pool() {
        let id = network_runtime().id();
        let callers: Vec<_> = (0..8).map(|_| std::thread::spawn(|| network_runtime().id())).collect();
        for caller in callers {
            assert_eq!(caller.join().unwrap(), id);
        }
    }

    #[test]
    fn timers_progress_during_a_blocked_platform_call() {
        let handle = network_runtime();
        let (started, wait_for_call) = mpsc::channel();
        let (release, hold) = mpsc::channel();
        let busy = handle.spawn(async move {
            started.send(()).unwrap();
            hold.recv_timeout(Duration::from_secs(6)).unwrap();
        });
        wait_for_call.recv_timeout(Duration::from_secs(3)).unwrap();
        let (tick, notify) = mpsc::channel();
        let other = network_runtime().spawn(async move {
            tokio::time::sleep(Duration::from_millis(20)).await;
            tick.send(()).unwrap();
        });
        let result = notify.recv_timeout(Duration::from_secs(3));
        release.send(()).unwrap();
        handle.block_on(busy).unwrap();
        handle.block_on(other).unwrap();
        result.expect("a viewer timer was stalled by another session");
    }
}
