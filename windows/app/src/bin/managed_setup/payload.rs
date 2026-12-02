use std::fs::{File, OpenOptions};
use std::io;
use std::path::{Path, PathBuf};

pub(super) const APP: &str = "QuietDesk-Managed.exe";
pub(super) const SERVICE: &str = "QuietDeskManagedService.exe";
pub(super) const WORKER: &str = "QuietDeskMachine.exe";
pub(super) const PAYLOAD: [&str; 3] = [SERVICE, WORKER, APP];

pub(super) fn next(transaction: &Path, name: &str) -> PathBuf {
    transaction.join(format!("{name}.next.exe"))
}

pub(super) fn previous(transaction: &Path, name: &str) -> PathBuf {
    transaction.join(format!("{name}.previous"))
}

pub(super) fn snapshot(source: &Path, destination: &Path) -> io::Result<()> {
    let mut output = OpenOptions::new().write(true).create_new(true).open(destination)?;
    io::copy(&mut File::open(source)?, &mut output)?;
    output.sync_all()
}

pub(super) fn stage(root: &Path, source: &Path, transaction: &Path, upgrade: bool, mut copy: impl FnMut(&Path, &Path) -> io::Result<()>) -> io::Result<()> {
    for name in PAYLOAD {
        copy(&source.join(name), &next(transaction, name))?;
        if upgrade {
            copy(&root.join(name), &previous(transaction, name))?;
        }
    }
    Ok(())
}

pub(super) fn publish(root: &Path, transaction: &Path, name: &str, rename: impl FnOnce(&Path, &Path) -> io::Result<()>) -> io::Result<()> {
    rename(&next(transaction, name), &root.join(name))
}

pub(super) fn restore(root: &Path, transaction: &Path, mut rename: impl FnMut(&Path, &Path) -> io::Result<()>) -> io::Result<()> {
    for name in PAYLOAD {
        let backup = previous(transaction, name);
        // An existing candidate was never published. A missing backup was
        // already consumed by a previous recovery attempt.
        if !next(transaction, name).try_exists()? && backup.try_exists()? {
            rename(&backup, &root.join(name))?;
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::sync::atomic::{AtomicU32, Ordering};

    struct Fixture(PathBuf);

    impl Fixture {
        fn new() -> Self {
            static SEQUENCE: AtomicU32 = AtomicU32::new(0);
            let parent = std::env::var_os("QUIETDESK_TEST_WORK").map(PathBuf::from).unwrap_or_else(std::env::temp_dir);
            let directory = parent.join(format!("quietdesk-managed-{}-{}", std::process::id(), SEQUENCE.fetch_add(1, Ordering::Relaxed)));
            fs::create_dir(&directory).unwrap();
            let fixture = Self(directory);
            for (name, generation) in [("current", b"old"), ("input", b"new")] {
                let directory = fixture.0.join(name);
                fs::create_dir(&directory).unwrap();
                for name in PAYLOAD {
                    fs::write(directory.join(name), generation).unwrap();
                }
            }
            fs::create_dir(fixture.0.join("transaction")).unwrap();
            let enrollment = fixture.0.join("current").join("MachineState");
            fs::create_dir(&enrollment).unwrap();
            fs::write(enrollment.join("fixture"), b"synthetic enrollment").unwrap();
            fixture
        }

        fn paths(&self) -> (PathBuf, PathBuf, PathBuf) {
            (self.0.join("current"), self.0.join("input"), self.0.join("transaction"))
        }
    }

    impl Drop for Fixture {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.0);
        }
    }

    #[test]
    fn filling_disk_while_staging_leaves_all_live_files_intact() {
        let fixture = Fixture::new();
        let (root, input, transaction) = fixture.paths();
        let mut copies = 0;
        let result = stage(&root, &input, &transaction, true, |source, destination| {
            copies += 1;
            if copies == 4 {
                return Err(io::ErrorKind::StorageFull.into());
            }
            snapshot(source, destination)
        });
        assert_eq!(result.unwrap_err().kind(), io::ErrorKind::StorageFull);
        for name in PAYLOAD {
            assert_eq!(fs::read(root.join(name)).unwrap(), b"old");
        }
    }

    #[test]
    fn power_loss_during_switch_and_during_recovery_can_be_retried() {
        let fixture = Fixture::new();
        let (root, input, transaction) = fixture.paths();
        stage(&root, &input, &transaction, true, snapshot).unwrap();
        for name in [SERVICE, WORKER] {
            publish(&root, &transaction, name, |from, to| fs::rename(from, to)).unwrap();
        }
        let result = restore(&root, &transaction, |from, to| {
            if to.ends_with(WORKER) {
                return Err(io::ErrorKind::Interrupted.into());
            }
            fs::rename(from, to)
        });
        assert_eq!(result.unwrap_err().kind(), io::ErrorKind::Interrupted);
        restore(&root, &transaction, |from, to| fs::rename(from, to)).unwrap();
        assert_eq!(fs::read(root.join("MachineState").join("fixture")).unwrap(), b"synthetic enrollment");
        for name in PAYLOAD {
            assert_eq!(fs::read(root.join(name)).unwrap(), b"old");
        }
    }

    #[test]
    fn failed_service_probe_leaves_the_desktop_in_place() {
        let fixture = Fixture::new();
        let (root, input, transaction) = fixture.paths();
        stage(&root, &input, &transaction, true, snapshot).unwrap();
        for name in [SERVICE, WORKER] {
            publish(&root, &transaction, name, |from, to| fs::rename(from, to)).unwrap();
        }
        restore(&root, &transaction, |from, to| {
            assert!(!to.ends_with(APP));
            fs::rename(from, to)
        })
        .unwrap();
        for name in PAYLOAD {
            assert_eq!(fs::read(root.join(name)).unwrap(), b"old");
        }
    }
}
