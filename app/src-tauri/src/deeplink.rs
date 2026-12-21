//! Handling of `astra://` URLs from both cold start and single-instance
//! handoff. Opening a link only brings the window forward and pre-fills the
//! add dialog on the page — nothing is ever added silently.

use std::collections::VecDeque;
use std::sync::Mutex;

use tauri::{AppHandle, Emitter, State};

/// Emitted to the main window when an `astra://` URL arrives after the page
/// has finished mounting its listener.
pub const EVENT_OPEN: &str = "deeplink://open";

const SCHEME: &str = "astra://";
const MAX_QUEUED: usize = 16;

struct Inner {
    ready: bool,
    queue: VecDeque<String>,
}

/// Holds `astra://` URLs that arrived before the page called `deeplink_take`,
/// then switches to direct event delivery without duplicates or drops.
pub struct Pending {
    inner: Mutex<Inner>,
}

impl Pending {
    pub fn new(initial: Option<String>) -> Self {
        let mut queue = VecDeque::new();
        if let Some(url) = initial {
            queue.push_back(url);
        }
        Self {
            inner: Mutex::new(Inner {
                ready: false,
                queue,
            }),
        }
    }

    /// Marks the page as unloaded so links arriving while no main window
    /// exists are queued until the recreated page calls `deeplink_take`.
    pub fn reset(&self) {
        if let Ok(mut inner) = self.inner.lock() {
            inner.ready = false;
        }
    }

    pub fn deliver(&self, app: &AppHandle, url: String) {
        let emit_now = {
            let Ok(mut inner) = self.inner.lock() else {
                return;
            };
            if inner.ready {
                true
            } else {
                if inner.queue.len() >= MAX_QUEUED {
                    inner.queue.pop_front();
                }
                inner.queue.push_back(url.clone());
                false
            }
        };
        if emit_now {
            let _ = app.emit(EVENT_OPEN, url);
        }
    }
}

/// Finds the first `astra://` argument in a process argv slice (skipping
/// argv[0], the executable path).
pub fn extract_from_argv<S: AsRef<str>>(args: &[S]) -> Option<String> {
    args.iter().skip(1).find_map(|raw| normalize(raw.as_ref()))
}

fn normalize(raw: &str) -> Option<String> {
    let trimmed = raw.trim_matches(|c: char| c.is_whitespace() || c == '\u{FEFF}');
    if trimmed
        .get(..SCHEME.len())
        .is_some_and(|prefix| prefix.eq_ignore_ascii_case(SCHEME))
    {
        Some(trimmed.to_string())
    } else {
        None
    }
}

/// Called by the page once its `deeplink://open` listener is attached; returns
/// any URLs that arrived while the window was still starting up.
#[tauri::command]
pub fn deeplink_take(pending: State<'_, Pending>) -> Vec<String> {
    let Ok(mut inner) = pending.inner.lock() else {
        return Vec::new();
    };
    inner.ready = true;
    inner.queue.drain(..).collect()
}

#[cfg(test)]
mod tests {
    use super::extract_from_argv;

    #[test]
    fn extracts_astra_url_from_argv() {
        let args = ["Astra.exe", "--hidden", "astra://add?url=https%3A%2F%2Fexample.com%2Fsub"];
        assert_eq!(
            extract_from_argv(&args).as_deref(),
            Some("astra://add?url=https%3A%2F%2Fexample.com%2Fsub")
        );
    }

    #[test]
    fn handles_uppercase_scheme_and_whitespace() {
        let args = ["Astra.exe", "  ASTRA://import/https://example.com/sub  "];
        assert_eq!(
            extract_from_argv(&args).as_deref(),
            Some("ASTRA://import/https://example.com/sub")
        );
        let bom_args = ["Astra.exe", "\u{FEFF} astra://add/https://example.com/sub "];
        assert_eq!(
            extract_from_argv(&bom_args).as_deref(),
            Some("astra://add/https://example.com/sub")
        );
    }

    #[test]
    fn ignores_non_astra_args_and_argv0() {
        let args = ["astra://fake-exe", "--hidden", "https://example.com"];
        assert_eq!(extract_from_argv(&args), None);
    }

    #[test]
    fn handles_utf8_args_without_panicking() {
        let args = ["Astra.exe", "привет://мир", "astra://add/vless://id@host:443"];
        assert_eq!(
            extract_from_argv(&args).as_deref(),
            Some("astra://add/vless://id@host:443")
        );
    }
}
