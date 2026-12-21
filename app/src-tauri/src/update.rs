//! Updates from GitHub releases through tauri-plugin-updater, driven by the
//! page (lib/update.svelte.ts) with three commands: check, download,
//! install. The key and the address are in tauri.conf.json.
//!
//! The plugin's own commands are not used. Its default hook before the
//! installer starts is `cleanup_before_exit`, which destroys the windows and
//! the tray icon, and on Windows it runs before ShellExecute - that is,
//! before the UAC prompt is answered. A declined prompt then left a process
//! with no window and no tray icon (seen in the stage 08b check), and
//! single-instance handed every new start of Strelka to that process. Here
//! the hook only takes the tray icon down, so that no ghost icon outlives
//! the process; a failed start puts it back, and the page says what went
//! wrong in the window that is still there.

use std::sync::Mutex;
use std::time::Duration;

use serde::Serialize;
use tauri::{ipc::Channel, AppHandle, State};
use tauri_plugin_updater::{Update, UpdaterExt};

use crate::tray;

const CHECK_TIMEOUT: Duration = Duration::from_secs(30);

struct Downloaded {
    version: String,
    bytes: Vec<u8>,
}

struct Slot<U = Update> {
    update: Option<(String, U)>,
    /// Verified bytes for `update`'s version, cleared whenever another version replaces it.
    package: Option<Downloaded>,
    /// True while downloading or installing so a late check cannot swap the update underneath.
    busy: bool,
}

impl<U> Default for Slot<U> {
    fn default() -> Self {
        Self {
            update: None,
            package: None,
            busy: false,
        }
    }
}

impl<U: Clone> Slot<U> {
    fn store_check(&mut self, found: Option<(String, U)>) {
        if !self.busy {
            self.update = found;
            self.package = None;
        }
    }

    fn begin_download(&mut self, expected: Option<&str>) -> Result<(String, U), String> {
        if self.busy {
            return Err("update already in progress".into());
        }
        let (version, update) = self.update.clone().ok_or("nothing to download")?;
        if let Some(want) = expected {
            if version != want {
                return Err(format!("pending update changed ({version} != {want})"));
            }
        }
        self.package = None;
        self.busy = true;
        Ok((version, update))
    }

    fn finish_download(&mut self, version: String, bytes: Vec<u8>) {
        self.package = Some(Downloaded { version, bytes });
    }

    fn begin_install(&mut self) -> Result<(U, Vec<u8>), String> {
        if self.busy {
            return Err("update already in progress".into());
        }
        let (version, update) = self.update.clone().ok_or("nothing to install")?;
        let package = self.package.take().ok_or("nothing downloaded")?;
        if package.version != version {
            return Err(format!(
                "downloaded package version mismatch ({} != {version})",
                package.version
            ));
        }
        self.busy = true;
        Ok((update, package.bytes))
    }
}

/// The update on offer and, once downloaded and verified, its package.
#[derive(Default)]
pub struct Pending {
    slot: Mutex<Slot>,
}

impl Pending {
    /// True while a download, verified package awaiting install, or installer
    /// launch is in progress; the tray must not unload the main window in the
    /// middle of an update.
    pub fn is_busy(&self) -> bool {
        self.slot
            .lock()
            .map(|s| s.busy || s.package.is_some())
            .unwrap_or(false)
    }
}

struct BusyGuard<'a, U = Update>(&'a Mutex<Slot<U>>);

impl<U> Drop for BusyGuard<'_, U> {
    fn drop(&mut self) {
        if let Ok(mut slot) = self.0.lock() {
            slot.busy = false;
        }
    }
}

/// What the dialog shows; `date` is RFC 3339 as latest.json has it.
#[derive(Serialize)]
pub struct Offer {
    version: String,
    date: Option<String>,
    notes: String,
}

#[derive(Clone, Serialize)]
#[serde(tag = "event", rename_all = "lowercase")]
pub enum Progress {
    /// Bytes so far, and the size when the server said it.
    Chunk { got: u64, total: Option<u64> },
    /// All bytes are in; the signature is checked next.
    Downloaded,
}

#[tauri::command]
pub async fn update_check(
    app: AppHandle,
    pending: State<'_, Pending>,
) -> Result<Option<Offer>, String> {
    let hook = app.clone();
    let updater = app
        .updater_builder()
        .timeout(CHECK_TIMEOUT)
        // Ask intermediate proxies not to serve a cached latest.json redirect or body.
        .header("Cache-Control", "no-cache")
        .map_err(|e| e.to_string())?
        .header("Pragma", "no-cache")
        .map_err(|e| e.to_string())?
        .on_before_exit(move || tray::set_visible(&hook, false))
        .build()
        .map_err(|e| e.to_string())?;
    let found = updater.check().await.map_err(|e| e.to_string())?;
    let offer = found.as_ref().map(|u| Offer {
        version: u.version.clone(),
        date: u
            .raw_json
            .get("pub_date")
            .and_then(|v| v.as_str())
            .map(str::to_owned),
        notes: u.body.as_deref().unwrap_or_default().trim().to_owned(),
    });
    let entry = found.map(|u| (u.version.clone(), u));
    pending.slot.lock().unwrap().store_check(entry);
    Ok(offer)
}

/// Downloads the package and checks its signature; progress goes to the
/// page over the channel.
#[tauri::command]
pub async fn update_download(
    pending: State<'_, Pending>,
    version: Option<String>,
    progress: Channel<Progress>,
) -> Result<(), String> {
    let (resolved_version, update) = pending
        .slot
        .lock()
        .unwrap()
        .begin_download(version.as_deref())?;
    let _guard = BusyGuard(&pending.slot);

    let mut got = 0u64;
    let bytes = update
        .download(
            |chunk, total| {
                got += chunk as u64;
                let _ = progress.send(Progress::Chunk { got, total });
            },
            || {
                let _ = progress.send(Progress::Downloaded);
            },
        )
        .await
        .map_err(|e| e.to_string())?;

    pending
        .slot
        .lock()
        .unwrap()
        .finish_download(resolved_version, bytes);
    Ok(())
}

/// Starts the installer. On success the plugin ends this process and the
/// installer starts Strelka again; only a failure comes back here - most
/// often a declined UAC prompt.
#[tauri::command]
pub async fn update_install(app: AppHandle, pending: State<'_, Pending>) -> Result<(), String> {
    let (update, package) = pending.slot.lock().unwrap().begin_install()?;
    let _guard = BusyGuard(&pending.slot);

    // ShellExecute waits for the UAC prompt; the window must keep drawing.
    let result = tauri::async_runtime::spawn_blocking(move || update.install(package))
        .await
        .map_err(|e| e.to_string())?;
    tray::set_visible(&app, true);
    result.map_err(|e| e.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rejects_mismatched_download_version() {
        let mut slot = Slot::default();
        slot.store_check(Some(("0.2.4".to_string(), "pkg-0.2.4")));
        let err = slot.begin_download(Some("0.2.1")).unwrap_err();
        assert!(err.contains("0.2.4"));
        assert!(!slot.busy);
    }

    #[test]
    fn late_check_cannot_clobber_active_download_or_package() {
        let mutex = Mutex::new(Slot::default());
        mutex
            .lock()
            .unwrap()
            .store_check(Some(("0.2.1".to_string(), "pkg-0.2.1")));
        {
            let (ver, _) = mutex
                .lock()
                .unwrap()
                .begin_download(Some("0.2.1"))
                .unwrap();
            let _guard = BusyGuard(&mutex);
            // A concurrent check finishing during download must be ignored.
            mutex
                .lock()
                .unwrap()
                .store_check(Some(("0.2.4".to_string(), "pkg-0.2.4")));
            mutex
                .lock()
                .unwrap()
                .finish_download(ver, vec![1, 2, 3]);
        }
        assert!(!mutex.lock().unwrap().busy);
        let (update, bytes) = mutex.lock().unwrap().begin_install().unwrap();
        assert_eq!(update, "pkg-0.2.1");
        assert_eq!(bytes, vec![1, 2, 3]);
    }

    #[test]
    fn newer_check_replaces_stale_update_and_drops_old_package() {
        let mut slot = Slot::default();
        slot.store_check(Some(("0.2.1".to_string(), "pkg-0.2.1")));
        let (ver, _) = slot.begin_download(Some("0.2.1")).unwrap();
        slot.finish_download(ver, vec![9, 9]);
        slot.busy = false;

        slot.store_check(Some(("0.2.4".to_string(), "pkg-0.2.4")));
        assert!(slot.package.is_none());
        let err = slot.begin_install().unwrap_err();
        assert_eq!(err, "nothing downloaded");
    }

    #[test]
    fn stays_protected_between_download_finish_and_install_start() {
        let mut slot = Slot::default();
        slot.store_check(Some(("0.2.8".to_string(), "pkg-0.2.8")));
        assert!(!(slot.busy || slot.package.is_some()));

        let (ver, _) = slot.begin_download(Some("0.2.8")).unwrap();
        assert!(slot.busy || slot.package.is_some());
        slot.finish_download(ver, vec![1, 2, 3]);
        slot.busy = false;
        // Downloaded package still awaits `update_install`, so tray must wait.
        assert!(slot.busy || slot.package.is_some());

        let _ = slot.begin_install().unwrap();
        assert!(slot.busy);
        slot.busy = false;
        // Once install ends (e.g. declined UAC), unloading is allowed again.
        assert!(!(slot.busy || slot.package.is_some()));
    }
}
