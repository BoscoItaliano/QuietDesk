//! A service response is scoped to the selected machine and login generation.
//! It never changes the desktop's availability or its connection options.
use super::account::{Account, DirectoryDevice, Membership, Snapshot, unix_time};
use super::localization::Message as L;
use quietdesk_core::account::AccountBridge;
use serde_json::{Value, json};
use std::sync::mpsc;
use std::time::{Duration, Instant};
use uuid::Uuid;

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct Target {
    owner: Membership,
    generation: u64,
    epoch: u64,
    device: Uuid,
    machine: Uuid,
    version: i64,
}

impl Target {
    pub(super) fn from_device(state: &Snapshot, peer: &DirectoryDevice, now: i64) -> Option<Self> {
        if !state.server.features.windows_boot_check || !state.server.features.managed_machines || peer.device.uuid == state.device.uuid {
            return None;
        }
        peer.boot_service_until(now)?;
        let machine = peer.managed_machine.as_ref()?;
        Some(Self {
            owner: state.membership()?,
            generation: state.helper_generation,
            epoch: state.directory_epoch,
            device: peer.device.uuid,
            machine: machine.id,
            version: machine.version.filter(|v| *v > 0)?,
        })
    }

    fn current(&self, state: &Snapshot, now: i64) -> bool {
        state.devices.iter().find(|p| p.device.uuid == self.device).and_then(|p| Self::from_device(state, p, now)).as_ref() == Some(self)
    }

    fn read(&self, reply: &Value, nonce: Uuid, now: i64) -> Option<Progress> {
        let receipt = &reply["bootCheck"];
        let expires = receipt["expiresAt"].as_i64()?;
        if reply["id"] != json!(self.machine)
            || reply["deviceUUID"] != json!(self.device)
            || reply["version"] != self.version
            || reply["state"] != "bound"
            || reply["onlineRole"] != "agent"
            || reply["onlineUntil"].as_i64()? <= now
            || receipt["id"] != json!(nonce)
            || expires <= now
            || expires > now.saturating_add(50)
        {
            return None;
        }
        match receipt.get("respondedAt") {
            None => Some(Progress::Waiting),
            Some(value) => {
                let at = value.as_i64()?;
                (at > 0 && at < expires && at <= reply["lastSeen"].as_i64()? && expires - at <= 45).then_some(Progress::Received)
            }
        }
    }

    fn run(&self, account: &Account, cancel: mpsc::Receiver<()>, until: Instant) -> Option<Progress> {
        let nonce = Uuid::new_v4();
        let mut action = "checkBoot";
        while Instant::now() < until && matches!(cancel.try_recv(), Err(mpsc::TryRecvError::Empty)) {
            if !self.current(account.current_snapshot()?.as_ref(), unix_time()) {
                return None;
            }
            let params = json!({"action":action,"id":self.machine,"version":self.version,"deviceUUID":self.device,"checkID":nonce});
            let reply = account.request("account.machines.manage", params).ok()?;
            if self.read(&reply, nonce, unix_time())? == Progress::Received {
                return Some(Progress::Received);
            }
            action = "readBootCheck";
            if !matches!(cancel.recv_timeout(Duration::from_secs(3)), Err(mpsc::RecvTimeoutError::Timeout)) {
                break;
            }
        }
        None
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn boot_check_binds_responses_to_device_nonce_epoch_and_lease() {
        let mut state = crate::win::account_lines::verification_snapshot();
        let (machine, device, nonce) = (Uuid::new_v4(), Uuid::new_v4(), Uuid::new_v4());
        state.devices = vec![
            serde_json::from_value(json!({
                "uuid":device,"nid":123456788,"name":"test","self":false,"platform":"windows",
                "lastSeen":1,"status":"offline","managedMachine":{"id":machine,"version":7,"onlineRole":"agent","lastSeen":100,"onlineUntil":190}
            }))
            .unwrap(),
        ];
        assert!(Target::from_device(&state, &state.devices[0], 105).is_none());
        state.server.features.windows_boot_check = true;
        state.server.features.managed_machines = true;
        let target = Target::from_device(&state, &state.devices[0], 105).unwrap();
        assert!(target.current(&state, 110));
        assert!(!target.current(&state, 190));
        let mut reply = json!({"id":machine,"deviceUUID":device,"version":7,"state":"bound","onlineRole":"agent",
            "onlineUntil":190,"lastSeen":115,"bootCheck":{"id":nonce,"expiresAt":150}});
        assert_eq!(target.read(&reply, nonce, 110), Some(Progress::Waiting));
        reply["bootCheck"]["respondedAt"] = json!(115);
        assert_eq!(target.read(&reply, nonce, 116), Some(Progress::Received));
        assert_eq!(target.read(&reply, nonce, 150), None);
        assert_eq!(target.read(&reply, Uuid::new_v4(), 116), None);
        for (name, value) in [
            ("id", json!(device)),
            ("deviceUUID", json!(machine)),
            ("version", json!(8)),
            ("state", json!("retired")),
            ("onlineRole", json!("host")),
            ("onlineUntil", json!(110)),
            ("lastSeen", json!(113)),
        ] {
            let mut invalid = reply.clone();
            invalid[name] = value;
            assert_eq!(target.read(&invalid, nonce, 116), None);
        }
        state.directory_epoch += 1;
        assert!(!target.current(&state, 116));
        state.directory_epoch -= 1;
        state.helper_generation += 1;
        assert!(!target.current(&state, 116));
        state.helper_generation -= 1;
        state.devices[0].managed_machine.as_mut().unwrap().version = Some(8);
        assert!(!target.current(&state, 116));
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Progress {
    Waiting,
    Received,
    Failed,
}

pub(super) struct Check {
    target: Target,
    progress: Progress,
    deadline: Instant,
    result: mpsc::Receiver<Progress>,
    _cancel: mpsc::Sender<()>,
}

impl Check {
    pub(super) fn pending_for(&self, target: &Target) -> bool {
        self.progress == Progress::Waiting && self.target == *target
    }

    pub(super) fn toggle(slot: &mut Option<Self>, target: Target, account: &Account) {
        if slot.take().is_some_and(|old| old.pending_for(&target)) {
            return;
        }
        let (send, result) = mpsc::sync_channel(1);
        let (stop, cancel) = mpsc::channel();
        let deadline = Instant::now() + Duration::from_secs(45);
        let worker = target.clone();
        let client = account.clone();
        let _ = std::thread::Builder::new().name("quietdesk-boot-check".into()).spawn(move || {
            let _ = send.send(worker.run(&client, cancel, deadline).unwrap_or(Progress::Failed));
        });
        *slot = Some(Self { target, progress: Progress::Waiting, deadline, result, _cancel: stop });
    }

    pub(super) fn refresh(slot: &mut Option<Self>, state: &Snapshot, now: i64) -> bool {
        let Some(check) = slot else { return false };
        let elapsed = Instant::now() >= check.deadline;
        if !check.target.current(state, now) || (elapsed && check.progress != Progress::Waiting) {
            *slot = None;
            return true;
        }
        if check.progress != Progress::Waiting {
            return false;
        }
        check.progress = match check.result.try_recv() {
            _ if elapsed => Progress::Failed,
            Ok(result) => result,
            Err(mpsc::TryRecvError::Empty) => return false,
            Err(mpsc::TryRecvError::Disconnected) => Progress::Failed,
        };
        check.deadline = Instant::now() + Duration::from_secs(12);
        true
    }

    pub(super) fn label(&self, id: Uuid) -> Option<&'static str> {
        (self.target.device == id).then(|| match self.progress {
            Progress::Waiting => L::boot_pending.text(),
            Progress::Received => L::boot_reply.text(),
            Progress::Failed => L::boot_failed.text(),
        })
    }
}
