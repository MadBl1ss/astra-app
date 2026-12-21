//! Shell-owned preferences persisted outside WebView2 so `--hidden` startup
//! can decide whether to skip creating any WebView2 window at all.
//!
//! Stored alongside `.window-state.json` in `app_config_dir()/shell.json`.

use std::path::{Path, PathBuf};
use std::sync::Mutex;

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager, State};

const FILENAME: &str = "shell.json";

fn default_unload() -> bool {
    true
}

fn default_theme() -> String {
    "dark".to_string()
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ShellPrefs {
    /// Destroy WebView2 windows after hiding to the tray and skip creating
    /// them on `--hidden` startup so idle background VRAM stays at 0 MiB.
    #[serde(default = "default_unload")]
    pub unload_in_tray: bool,
    /// Mirrors the "system notifications" toggle. `None` until the page
    /// migrates any pre-existing value from `localStorage`.
    #[serde(default)]
    pub system_toasts: Option<bool>,
    /// Resolved theme (`"dark"` or `"light"`) for lazily created toast windows.
    #[serde(default = "default_theme")]
    pub theme: String,
}

impl Default for ShellPrefs {
    fn default() -> Self {
        Self {
            unload_in_tray: true,
            system_toasts: None,
            theme: default_theme(),
        }
    }
}

impl ShellPrefs {
    pub fn use_system_toasts(&self) -> bool {
        self.system_toasts.unwrap_or(false)
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ShellPrefsPatch {
    pub unload_in_tray: Option<bool>,
    pub system_toasts: Option<bool>,
    pub theme: Option<String>,
}

pub struct Store {
    path: PathBuf,
    current: Mutex<ShellPrefs>,
}

impl Store {
    pub fn load(app: &AppHandle) -> Self {
        let dir = app.path().app_config_dir().unwrap_or_else(|_| {
            #[cfg(unix)]
            if let Some(base) = std::env::var_os("XDG_CONFIG_HOME")
                .filter(|v| !v.is_empty())
                .map(PathBuf::from)
                .or_else(|| std::env::var_os("HOME").map(|h| PathBuf::from(h).join(".config")))
            {
                return base.join("astra");
            }
            std::env::temp_dir().join("astra")
        });
        Self::load_at(dir.join(FILENAME))
    }

    pub fn load_at(path: PathBuf) -> Self {
        let prefs = read_file(&path).unwrap_or_default();
        Self {
            path,
            current: Mutex::new(prefs),
        }
    }

    pub fn get(&self) -> ShellPrefs {
        self.current.lock().unwrap().clone()
    }

    pub fn apply(&self, patch: ShellPrefsPatch) -> Result<(ShellPrefs, ShellPrefs), String> {
        let mut guard = self.current.lock().unwrap();
        let prev = guard.clone();
        let mut updated = prev.clone();
        if let Some(unload) = patch.unload_in_tray {
            updated.unload_in_tray = unload;
        }
        if let Some(sys) = patch.system_toasts {
            updated.system_toasts = Some(sys);
        }
        if let Some(theme) = patch.theme {
            if theme == "dark" || theme == "light" {
                updated.theme = theme;
            }
        }
        if updated == prev {
            return Ok((prev, updated));
        }
        write_atomic(&self.path, &updated)?;
        *guard = updated.clone();
        Ok((prev, updated))
    }
}

fn read_file(path: &Path) -> Option<ShellPrefs> {
    let bytes = std::fs::read(path).ok()?;
    let mut prefs: ShellPrefs = serde_json::from_slice(&bytes).ok()?;
    if prefs.theme != "dark" && prefs.theme != "light" {
        prefs.theme = default_theme();
    }
    Some(prefs)
}

fn write_atomic(path: &Path, prefs: &ShellPrefs) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("create prefs dir: {e}"))?;
    }
    let data = serde_json::to_vec_pretty(prefs).map_err(|e| format!("encode prefs: {e}"))?;
    let tmp = path.with_extension("json.tmp");
    std::fs::write(&tmp, &data).map_err(|e| format!("write prefs: {e}"))?;
    if let Err(err) = std::fs::rename(&tmp, path) {
        // On Windows `rename` can fail if the target already exists and a
        // reader briefly holds it; fall back to direct write and clean temp.
        let _ = std::fs::remove_file(&tmp);
        std::fs::write(path, &data).map_err(|e| format!("save prefs ({err}): {e}"))?;
    }
    Ok(())
}

#[tauri::command]
pub fn shell_prefs_get(store: State<'_, Store>) -> ShellPrefs {
    store.get()
}

#[tauri::command]
pub async fn shell_prefs_set(
    app: AppHandle,
    store: State<'_, Store>,
    patch: ShellPrefsPatch,
) -> Result<ShellPrefs, String> {
    let (prev, next) = store.apply(patch)?;
    if prev.unload_in_tray != next.unload_in_tray {
        crate::tray::on_unload_pref_changed(&app, next.unload_in_tray);
    }
    if prev.system_toasts != next.system_toasts || prev.theme != next.theme {
        crate::toasts::on_prefs_changed(&app, next.use_system_toasts(), &next.theme);
    }
    Ok(next)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn temp_path(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "astra-prefs-test-{}-{name}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        dir.join(FILENAME)
    }

    #[test]
    fn defaults_to_unload_enabled_and_dark_theme() {
        let path = temp_path("defaults");
        let store = Store::load_at(path.clone());
        let p = store.get();
        assert!(p.unload_in_tray);
        assert_eq!(p.system_toasts, None);
        assert!(!p.use_system_toasts());
        assert_eq!(p.theme, "dark");
    }

    #[test]
    fn persists_partial_patches_and_ignores_invalid_theme() {
        let path = temp_path("persist");
        let store = Store::load_at(path.clone());
        let (prev, updated) = store
            .apply(ShellPrefsPatch {
                unload_in_tray: Some(false),
                system_toasts: Some(true),
                theme: Some("light".into()),
            })
            .unwrap();
        assert!(prev.unload_in_tray);
        assert!(!updated.unload_in_tray);
        assert_eq!(updated.system_toasts, Some(true));
        assert_eq!(updated.theme, "light");

        let (_, ignored) = store
            .apply(ShellPrefsPatch {
                theme: Some("neon".into()),
                ..Default::default()
            })
            .unwrap();
        assert_eq!(ignored.theme, "light");

        let reloaded = Store::load_at(path.clone()).get();
        assert_eq!(reloaded, updated);
        let _ = std::fs::remove_dir_all(path.parent().unwrap());
    }

    #[test]
    fn recovers_gracefully_from_corrupt_json() {
        let path = temp_path("corrupt");
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(&path, b"{not json").unwrap();
        let store = Store::load_at(path.clone());
        assert_eq!(store.get(), ShellPrefs::default());
        let _ = std::fs::remove_dir_all(path.parent().unwrap());
    }
}
