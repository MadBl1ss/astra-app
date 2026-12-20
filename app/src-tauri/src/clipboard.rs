//! Reads plain text from the user's clipboard directly via Win32 so the
//! window can offer a gentle import hint or paste button without triggering
//! WebView2's browser clipboard permission prompt.

#[cfg(windows)]
mod imp {
    use std::time::Duration;

    use windows::Win32::Foundation::HGLOBAL;
    use windows::Win32::System::DataExchange::{
        CloseClipboard, GetClipboardData, IsClipboardFormatAvailable, OpenClipboard,
    };
    use windows::Win32::System::Memory::{GlobalLock, GlobalSize, GlobalUnlock};

    const CF_UNICODETEXT: u32 = 13;
    // Cap how much text is copied into JS: subscription/server links are short,
    // and we must never stall if the user copied a multi-megabyte document.
    const MAX_UTF16_UNITS: usize = 16 * 1024;
    const OPEN_ATTEMPTS: usize = 4;
    const OPEN_RETRY_DELAY: Duration = Duration::from_millis(15);

    struct ClipboardGuard;

    impl Drop for ClipboardGuard {
        fn drop(&mut self) {
            // SAFETY: only constructed after OpenClipboard succeeded.
            let _ = unsafe { CloseClipboard() };
        }
    }

    fn open_with_retry() -> bool {
        for attempt in 0..OPEN_ATTEMPTS {
            // SAFETY: None associates the open clipboard with the current task.
            if unsafe { OpenClipboard(None) }.is_ok() {
                return true;
            }
            if attempt + 1 < OPEN_ATTEMPTS {
                std::thread::sleep(OPEN_RETRY_DELAY);
            }
        }
        false
    }

    pub fn read_text() -> Result<Option<String>, String> {
        // Skip opening the clipboard entirely when it does not hold text.
        // SAFETY: pure read-only Win32 query.
        if unsafe { IsClipboardFormatAvailable(CF_UNICODETEXT) }.is_err() {
            return Ok(None);
        }
        if !open_with_retry() {
            return Ok(None);
        }
        let _guard = ClipboardGuard;

        // SAFETY: clipboard is open for the duration of _guard.
        let Ok(handle) = (unsafe { GetClipboardData(CF_UNICODETEXT) }) else {
            return Ok(None);
        };
        if handle.is_invalid() || handle.0.is_null() {
            return Ok(None);
        }
        let hglobal = HGLOBAL(handle.0);
        // SAFETY: hglobal comes from GetClipboardData(CF_UNICODETEXT).
        let byte_len = unsafe { GlobalSize(hglobal) };
        if byte_len < 2 {
            return Ok(None);
        }
        let ptr = unsafe { GlobalLock(hglobal) };
        if ptr.is_null() {
            return Ok(None);
        }

        let max_units = (byte_len / 2).min(MAX_UTF16_UNITS);
        // SAFETY: ptr is locked for byte_len bytes and aligned for u16 via GlobalAlloc.
        let slice = unsafe { std::slice::from_raw_parts(ptr as *const u16, max_units) };
        let len = slice.iter().position(|&c| c == 0).unwrap_or(slice.len());
        let text = String::from_utf16_lossy(&slice[..len]);

        // SAFETY: paired with the GlobalLock above while clipboard is still open.
        let _ = unsafe { GlobalUnlock(hglobal) };
        Ok(Some(text))
    }
}

#[cfg(not(windows))]
mod imp {
    pub fn read_text() -> Result<Option<String>, String> {
        Err("unsupported".to_string())
    }
}

/// Returns the current clipboard text if available, or null when empty / non-text.
/// Runs on a blocking worker so short Win32 lock retries never stall the UI thread.
#[tauri::command]
pub async fn clipboard_read() -> Result<Option<String>, String> {
    tokio::task::spawn_blocking(imp::read_text)
        .await
        .map_err(|e| e.to_string())?
}
