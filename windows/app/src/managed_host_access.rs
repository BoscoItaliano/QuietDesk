use std::fs::{self, OpenOptions};
use std::io::{self, Read, Write};
use std::path::PathBuf;
use std::time::Duration;

pub(crate) const LEASE: Duration = Duration::from_secs(12);

pub(crate) struct Access<C> {
    marker: Option<PathBuf>,
    binding: io::Result<Option<Vec<u8>>>,
    deadline: Option<C>,
}

impl<C: Copy + Ord + std::ops::Add<Duration, Output = C>> Access<C> {
    pub(crate) fn new(profile: Option<PathBuf>) -> Self {
        let marker = profile.map(|path| path.join("managed-host-binding"));
        let binding = marker.as_ref().map(|path| read_binding(path)).unwrap_or(Ok(None));
        Self { marker, binding, deadline: None }
    }

    pub(crate) fn refresh_binding(&mut self) {
        if !self.bound()
            && let Some(path) = &self.marker
        {
            self.binding = read_binding(path);
        }
    }

    pub(crate) fn bound(&self) -> bool {
        !matches!(self.binding, Ok(None))
    }

    pub(crate) fn deadline(&self) -> Option<C> {
        self.deadline
    }

    pub(crate) fn permits(&self, now: C) -> bool {
        !self.bound() || self.deadline.is_some_and(|deadline| now < deadline)
    }

    pub(crate) fn reset(&mut self) {
        self.deadline = None;
    }

    pub(crate) fn apply(&mut self, identity: &[u8], assigned: bool, detached: bool, required: bool, started: C) -> io::Result<()> {
        self.reset();
        if (detached || required) && !self.bound() {
            self.binding = match &self.marker {
                Some(marker) => write_binding(marker, identity),
                None => Ok(Some(identity.to_vec())),
            };
        }
        match &self.binding {
            Ok(Some(bound)) if bound == identity && assigned && !required && !detached => {
                self.deadline = Some(started + LEASE);
            }
            Err(error) => return Err(io::Error::new(error.kind(), "cannot retain managed binding")),
            _ => {}
        }
        Ok(())
    }
}

fn read_binding(path: &std::path::Path) -> io::Result<Option<Vec<u8>>> {
    match fs::File::open(path) {
        Ok(file) => {
            let mut binding = Vec::new();
            file.take(4096).read_to_end(&mut binding)?;
            Ok(Some(binding))
        }
        Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(None),
        Err(error) => Err(error),
    }
}

fn write_binding(path: &std::path::Path, identity: &[u8]) -> io::Result<Option<Vec<u8>>> {
    fs::create_dir_all(path.parent().expect("profile directory"))?;
    match OpenOptions::new().write(true).create_new(true).open(path) {
        Ok(mut file) => {
            file.write_all(identity)?;
            file.sync_all()?;
            Ok(Some(identity.to_vec()))
        }
        Err(error) if error.kind() == io::ErrorKind::AlreadyExists => read_binding(path),
        Err(error) => Err(error),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::{Instant, SystemTime, UNIX_EPOCH};

    #[test]
    fn strict_policy_and_expired_verification_survive_restart_without_affecting_another_profile() {
        let nonce = SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos();
        let fixture = std::env::temp_dir().join(format!("quietdesk-managed-host-{}-{nonce}", std::process::id()));
        struct Cleanup(PathBuf);
        impl Drop for Cleanup {
            fn drop(&mut self) {
                let _ = fs::remove_dir_all(&self.0);
            }
        }
        let _cleanup = Cleanup(fixture.clone());
        let enrolled = fixture.join("enrolled");
        let personal = fixture.join("personal");
        let now = Instant::now();
        let mut access = Access::new(Some(enrolled.clone()));
        let mut other_copy = Access::new(Some(enrolled.clone()));
        assert!(access.permits(now));
        access.apply(b"fixture", true, false, false, now).unwrap();
        other_copy.refresh_binding();
        assert!(other_copy.permits(now));
        assert!(access.permits(now + LEASE));
        access.apply(b"fixture", true, false, true, now).unwrap();
        assert!(!access.permits(now));
        other_copy.refresh_binding();
        assert!(!other_copy.permits(now));
        let mut reopened = Access::new(Some(enrolled.clone()));
        assert!(!reopened.permits(now));
        reopened.apply(b"fixture", false, false, false, now).unwrap();
        assert!(!reopened.permits(now));
        reopened.apply(b"replacement", true, false, false, now).unwrap();
        assert!(!reopened.permits(now));
        reopened.apply(b"fixture", true, false, false, now).unwrap();
        assert!(reopened.permits(now));
        assert_eq!(reopened.deadline(), Some(now + LEASE));
        assert!(!reopened.permits(now + LEASE));
        reopened.reset();
        assert!(!reopened.permits(now));
        reopened.apply(b"fixture", false, true, false, now).unwrap();
        assert!(!reopened.permits(now));
        assert!(Access::new(Some(personal)).permits(now));
        fs::remove_file(enrolled.join("managed-host-binding")).unwrap();
        assert!(Access::new(Some(enrolled)).permits(now));
    }
}
