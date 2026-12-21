//! User-session window enumeration and executable icon/description lookup for
//! the "From running" picker in Rules. The daemon runs in Session 0 and cannot
//! see desktop windows; the Tauri window runs in the user's session and fills
//! in window titles, human-readable exe descriptions, and PNG icons.

use std::collections::HashMap;
use std::sync::{Arc, Mutex};

use base64::Engine;
use serde::Serialize;
use tauri::State;

const MAX_CACHE_ENTRIES: usize = 512;

#[derive(Clone, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ExeMeta {
    pub icon: Option<String>,
    pub description: Option<String>,
}

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct WindowProcess {
    pub name: String,
    pub path: String,
    pub title: String,
}

#[derive(Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct EnrichedProcesses {
    pub windows: Vec<WindowProcess>,
    /// Keyed by lowercased full executable path.
    pub meta: HashMap<String, ExeMeta>,
}

/// Caches extracted icons and file descriptions by lowercased `.exe` path so
/// opening the picker repeatedly does not hit disk or GDI again.
#[derive(Default)]
pub struct Cache {
    inner: Mutex<HashMap<String, ExeMeta>>,
}

impl Cache {
    fn get(&self, key: &str) -> Option<ExeMeta> {
        self.inner.lock().ok()?.get(key).cloned()
    }

    fn insert(&self, key: String, value: ExeMeta) {
        if let Ok(mut map) = self.inner.lock() {
            if map.len() >= MAX_CACHE_ENTRIES && !map.contains_key(&key) {
                map.clear();
            }
            map.insert(key, value);
        }
    }
}

/// Encodes straight RGBA pixels as a `data:image/png;base64,...` URI.
fn rgba_to_png_data_url(width: u32, height: u32, rgba: &[u8]) -> Option<String> {
    if width == 0 || height == 0 || rgba.len() != (width as usize) * (height as usize) * 4 {
        return None;
    }
    let mut out = Vec::with_capacity(1024);
    {
        let mut encoder = png::Encoder::new(&mut out, width, height);
        encoder.set_color(png::ColorType::Rgba);
        encoder.set_depth(png::BitDepth::Eight);
        encoder.set_compression(png::Compression::Fast);
        let mut writer = encoder.write_header().ok()?;
        writer.write_image_data(rgba).ok()?;
    }
    let encoded = base64::engine::general_purpose::STANDARD.encode(&out);
    Some(format!("data:image/png;base64,{encoded}"))
}

#[cfg(windows)]
mod imp {
    use std::collections::HashSet;
    use std::ffi::c_void;
    use std::mem::size_of;
    use std::path::Path;

    use windows::core::{BOOL, PCWSTR, PWSTR};
    use windows::Win32::Foundation::{CloseHandle, HANDLE, HWND, LPARAM, TRUE};
    use windows::Win32::Graphics::Dwm::{DwmGetWindowAttribute, DWMWA_CLOAKED};
    use windows::Win32::Graphics::Gdi::{
        DeleteObject, GetDC, GetDIBits, GetObjectW, ReleaseDC, BITMAP, BITMAPINFO,
        BITMAPINFOHEADER, BI_RGB, DIB_RGB_COLORS, HBITMAP, HDC, HGDIOBJ,
    };
    use windows::Win32::Storage::FileSystem::{
        GetFileVersionInfoSizeW, GetFileVersionInfoW, VerQueryValueW, FILE_FLAGS_AND_ATTRIBUTES,
    };
    use windows::Win32::System::Com::{CoInitializeEx, CoUninitialize, COINIT_APARTMENTTHREADED};
    use windows::Win32::System::Threading::{
        OpenProcess, QueryFullProcessImageNameW, PROCESS_NAME_WIN32,
        PROCESS_QUERY_LIMITED_INFORMATION,
    };
    use windows::Win32::UI::Shell::{
        ExtractIconExW, SHGetFileInfoW, SHFILEINFOW, SHGFI_ICON, SHGFI_LARGEICON,
    };
    use windows::Win32::UI::WindowsAndMessaging::{
        DestroyIcon, EnumWindows, GetIconInfo, GetWindow, GetWindowLongPtrW, GetWindowTextLengthW,
        GetWindowTextW, GetWindowThreadProcessId, IsWindowVisible, GWL_EXSTYLE, GW_OWNER, HICON,
        ICONINFO, WS_EX_TOOLWINDOW,
    };

    use super::{rgba_to_png_data_url, ExeMeta, WindowProcess};

    struct HandleGuard(HANDLE);
    impl Drop for HandleGuard {
        fn drop(&mut self) {
            if !self.0.is_invalid() {
                // SAFETY: owned process handle from OpenProcess.
                let _ = unsafe { CloseHandle(self.0) };
            }
        }
    }

    struct IconGuard(HICON);
    impl Drop for IconGuard {
        fn drop(&mut self) {
            if !self.0.is_invalid() {
                // SAFETY: owned HICON from SHGetFileInfoW / ExtractIconExW.
                let _ = unsafe { DestroyIcon(self.0) };
            }
        }
    }

    struct BitmapGuard(HBITMAP);
    impl Drop for BitmapGuard {
        fn drop(&mut self) {
            if !self.0.is_invalid() {
                // SAFETY: owned HBITMAP from GetIconInfo.
                let _ = unsafe { DeleteObject(HGDIOBJ(self.0.0)) };
            }
        }
    }

    struct ScreenDcGuard(HDC);
    impl Drop for ScreenDcGuard {
        fn drop(&mut self) {
            if !self.0.is_invalid() {
                // SAFETY: screen DC acquired via GetDC(None).
                let _ = unsafe { ReleaseDC(None, self.0) };
            }
        }
    }

    pub struct ComGuard(bool);
    impl ComGuard {
        pub fn init() -> Self {
            // SAFETY: initializes STA COM for SHGetFileInfoW on the worker thread.
            let hr = unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED) };
            Self(hr.is_ok())
        }
    }
    impl Drop for ComGuard {
        fn drop(&mut self) {
            if self.0 {
                // SAFETY: paired with a successful CoInitializeEx on the same thread.
                unsafe { CoUninitialize() };
            }
        }
    }

    fn to_wide(s: &str) -> Vec<u16> {
        s.encode_utf16().chain(std::iter::once(0)).collect()
    }

    fn system_root() -> String {
        let root = std::env::var("SystemRoot").unwrap_or_else(|_| r"C:\Windows".to_string());
        format!("{}\\", root.trim_end_matches('\\').to_lowercase())
    }

    fn process_path(pid: u32) -> Option<String> {
        // SAFETY: querying full image name for a PID with limited rights.
        let handle = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, pid) }.ok()?;
        let _guard = HandleGuard(handle);
        let mut buf = vec![0u16; 1024];
        let mut len = buf.len() as u32;
        // SAFETY: buf has len elements and receives a NUL-terminated UTF-16 path.
        unsafe {
            QueryFullProcessImageNameW(
                handle,
                PROCESS_NAME_WIN32,
                PWSTR(buf.as_mut_ptr()),
                &mut len,
            )
        }
        .ok()?;
        Some(String::from_utf16_lossy(&buf[..len as usize]))
    }

    struct EnumState {
        self_pid: u32,
        sys_root: String,
        seen_names: HashSet<String>,
        out: Vec<WindowProcess>,
    }

    unsafe extern "system" fn enum_cb(hwnd: HWND, lparam: LPARAM) -> BOOL {
        // SAFETY: lparam points to EnumState alive for the duration of EnumWindows.
        let state = unsafe { &mut *(lparam.0 as *mut EnumState) };

        if !unsafe { IsWindowVisible(hwnd) }.as_bool() {
            return TRUE;
        }
        // Skip DWM-cloaked windows (suspended UWP/Store apps and windows on
        // other virtual desktops that still report IsWindowVisible == TRUE).
        let mut cloaked: u32 = 0;
        if unsafe {
            DwmGetWindowAttribute(
                hwnd,
                DWMWA_CLOAKED,
                (&mut cloaked as *mut u32).cast(),
                size_of::<u32>() as u32,
            )
        }
        .is_ok()
            && cloaked != 0
        {
            return TRUE;
        }
        let ex_style = unsafe { GetWindowLongPtrW(hwnd, GWL_EXSTYLE) } as u32;
        if (ex_style & WS_EX_TOOLWINDOW.0) != 0 {
            return TRUE;
        }
        // Skip secondary dialogs owned by another visible window, while keeping
        // main windows whose framework uses a hidden helper owner window.
        if let Ok(owner) = unsafe { GetWindow(hwnd, GW_OWNER) } {
            if !owner.is_invalid() && !owner.0.is_null() && unsafe { IsWindowVisible(owner) }.as_bool() {
                return TRUE;
            }
        }

        let title_len = unsafe { GetWindowTextLengthW(hwnd) };
        if title_len <= 0 {
            return TRUE;
        }
        let mut title_buf = vec![0u16; (title_len as usize) + 1];
        let copied = unsafe { GetWindowTextW(hwnd, &mut title_buf) };
        if copied <= 0 {
            return TRUE;
        }
        let title = String::from_utf16_lossy(&title_buf[..copied as usize])
            .trim()
            .to_string();
        if title.is_empty() {
            return TRUE;
        }

        let mut pid = 0u32;
        unsafe { GetWindowThreadProcessId(hwnd, Some(&mut pid)) };
        if pid == 0 || pid == state.self_pid {
            return TRUE;
        }

        let Some(path) = process_path(pid) else {
            return TRUE;
        };
        if path.to_lowercase().starts_with(&state.sys_root) {
            return TRUE;
        }
        let Some(name) = Path::new(&path).file_name().and_then(|n| n.to_str()) else {
            return TRUE;
        };
        let key = name.to_lowercase();
        if !state.seen_names.insert(key) {
            return TRUE;
        }

        state.out.push(WindowProcess {
            name: name.to_string(),
            path,
            title,
        });
        TRUE
    }

    pub fn enum_windows() -> Vec<WindowProcess> {
        let mut state = EnumState {
            self_pid: std::process::id(),
            sys_root: system_root(),
            seen_names: HashSet::new(),
            out: Vec::new(),
        };
        // SAFETY: enum_cb only dereferences &mut state synchronously inside EnumWindows.
        let _ = unsafe { EnumWindows(Some(enum_cb), LPARAM((&mut state as *mut EnumState) as isize)) };
        state.out
    }

    pub fn read_exe_meta(path: &str) -> ExeMeta {
        if path.is_empty() || !Path::new(path).exists() {
            return ExeMeta::default();
        }
        ExeMeta {
            icon: extract_icon_data_url(path),
            description: read_file_description(path),
        }
    }

    pub fn extract_icon_data_url(path: &str) -> Option<String> {
        let wide = to_wide(path);
        let mut shfi = SHFILEINFOW::default();
        // SAFETY: wide is NUL-terminated and shfi matches its byte size.
        let ok = unsafe {
            SHGetFileInfoW(
                PCWSTR(wide.as_ptr()),
                FILE_FLAGS_AND_ATTRIBUTES(0),
                Some(&mut shfi),
                size_of::<SHFILEINFOW>() as u32,
                SHGFI_ICON | SHGFI_LARGEICON,
            )
        };
        let hicon = if ok != 0 && !shfi.hIcon.is_invalid() {
            shfi.hIcon
        } else {
            let mut large = HICON::default();
            // SAFETY: wide is NUL-terminated and large receives one HICON.
            let n = unsafe { ExtractIconExW(PCWSTR(wide.as_ptr()), 0, Some(&mut large), None, 1) };
            if n == 0 || large.is_invalid() {
                return None;
            }
            large
        };
        let _icon_guard = IconGuard(hicon);

        let mut info = ICONINFO::default();
        // SAFETY: hicon is valid and owned by _icon_guard.
        unsafe { GetIconInfo(hicon, &mut info) }.ok()?;
        let _color_guard = BitmapGuard(info.hbmColor);
        let _mask_guard = BitmapGuard(info.hbmMask);

        let hdc = unsafe { GetDC(None) };
        if hdc.is_invalid() {
            return None;
        }
        let _dc_guard = ScreenDcGuard(hdc);

        let (width, height, mut pixels) = if !info.hbmColor.is_invalid() {
            let mut bm = BITMAP::default();
            // SAFETY: bm receives BITMAP metadata for hbmColor.
            let got = unsafe {
                GetObjectW(
                    HGDIOBJ(info.hbmColor.0),
                    size_of::<BITMAP>() as i32,
                    Some((&mut bm as *mut BITMAP).cast()),
                )
            };
            if got == 0 || bm.bmWidth <= 0 || bm.bmHeight <= 0 || bm.bmWidth > 256 || bm.bmHeight > 256 {
                return None;
            }
            let w = bm.bmWidth as u32;
            let h = bm.bmHeight as u32;
            let mut buf = read_dib_bgra(hdc, info.hbmColor, w, h)?;

            // Legacy non-alpha icons leave all alpha bytes at 0 and store
            // transparency in hbmMask (0 = opaque, non-zero = transparent).
            let has_alpha = buf.chunks_exact(4).any(|px| px[3] != 0);
            if !has_alpha {
                if !info.hbmMask.is_invalid() {
                    if let Some(mask) = read_dib_bgra(hdc, info.hbmMask, w, h) {
                        for (px, m) in buf.chunks_exact_mut(4).zip(mask.chunks_exact(4)) {
                            px[3] = if m[0] == 0 { 255 } else { 0 };
                        }
                    } else {
                        for px in buf.chunks_exact_mut(4) {
                            px[3] = 255;
                        }
                    }
                } else {
                    for px in buf.chunks_exact_mut(4) {
                        px[3] = 255;
                    }
                }
            }
            (w, h, buf)
        } else {
            return None;
        };

        // BGRA -> RGBA.
        for px in pixels.chunks_exact_mut(4) {
            px.swap(0, 2);
        }
        rgba_to_png_data_url(width, height, &pixels)
    }

    fn read_dib_bgra(hdc: HDC, hbm: HBITMAP, width: u32, height: u32) -> Option<Vec<u8>> {
        let mut bmi = BITMAPINFO {
            bmiHeader: BITMAPINFOHEADER {
                biSize: size_of::<BITMAPINFOHEADER>() as u32,
                biWidth: width as i32,
                // Negative height requests a top-down DIB matching PNG row order.
                biHeight: -(height as i32),
                biPlanes: 1,
                biBitCount: 32,
                biCompression: BI_RGB.0,
                ..Default::default()
            },
            ..Default::default()
        };
        let mut buf = vec![0u8; (width as usize) * (height as usize) * 4];
        // SAFETY: buf is sized for width * height * 4 bytes of 32-bit BGRA data.
        let lines = unsafe {
            GetDIBits(
                hdc,
                hbm,
                0,
                height,
                Some(buf.as_mut_ptr().cast()),
                &mut bmi,
                DIB_RGB_COLORS,
            )
        };
        if lines == 0 {
            return None;
        }
        Some(buf)
    }

    /// Returns a byte slice within `buf` starting at `ptr` of `byte_len` bytes,
    /// avoiding aligned-pointer UB and out-of-bounds reads on malformed PE data.
    fn subslice_within(buf: &[u8], ptr: *const c_void, byte_len: usize) -> Option<&[u8]> {
        if ptr.is_null() || byte_len == 0 {
            return None;
        }
        let base = buf.as_ptr() as usize;
        let addr = ptr as usize;
        let offset = addr.checked_sub(base)?;
        let end = offset.checked_add(byte_len)?;
        buf.get(offset..end)
    }

    fn read_file_description(path: &str) -> Option<String> {
        let wide = to_wide(path);
        // SAFETY: wide is NUL-terminated.
        let size = unsafe { GetFileVersionInfoSizeW(PCWSTR(wide.as_ptr()), None) };
        if size == 0 || size > 4 * 1024 * 1024 {
            return None;
        }
        let mut data = vec![0u8; size as usize];
        // SAFETY: data has `size` bytes as reported by GetFileVersionInfoSizeW.
        unsafe { GetFileVersionInfoW(PCWSTR(wide.as_ptr()), Some(0), size, data.as_mut_ptr().cast()) }.ok()?;

        // Find the language/codepage pairs declared by the executable.
        let mut lang_cp: Vec<(u16, u16)> = Vec::new();
        let trans_query = to_wide(r"\VarFileInfo\Translation");
        let mut ptr: *mut c_void = std::ptr::null_mut();
        let mut len = 0u32;
        // SAFETY: data holds a valid version info block; ptr points into data.
        if unsafe { VerQueryValueW(data.as_ptr().cast(), PCWSTR(trans_query.as_ptr()), &mut ptr, &mut len) }.as_bool()
        {
            if let Some(bytes) = subslice_within(&data, ptr, len as usize) {
                for chunk in bytes.chunks_exact(4) {
                    let lang = u16::from_le_bytes([chunk[0], chunk[1]]);
                    let cp = u16::from_le_bytes([chunk[2], chunk[3]]);
                    lang_cp.push((lang, cp));
                }
            }
        }
        // Standard fallbacks: US English Unicode and Windows-1252.
        lang_cp.push((0x0409, 0x04b0));
        lang_cp.push((0x0409, 0x04e4));

        for field in ["FileDescription", "ProductName"] {
            for &(lang, cp) in &lang_cp {
                let query = to_wide(&format!(r"\StringFileInfo\{lang:04x}{cp:04x}\{field}"));
                let mut vptr: *mut c_void = std::ptr::null_mut();
                let mut vlen = 0u32;
                // SAFETY: data is valid version info and query is NUL-terminated.
                if unsafe { VerQueryValueW(data.as_ptr().cast(), PCWSTR(query.as_ptr()), &mut vptr, &mut vlen) }.as_bool()
                {
                    let Some(byte_len) = (vlen as usize).checked_mul(2) else {
                        continue;
                    };
                    let Some(bytes) = subslice_within(&data, vptr, byte_len) else {
                        continue;
                    };
                    let units: Vec<u16> = bytes
                        .chunks_exact(2)
                        .map(|c| u16::from_le_bytes([c[0], c[1]]))
                        .take_while(|&u| u != 0)
                        .collect();
                    let text = String::from_utf16_lossy(&units).trim().to_string();
                    if !text.is_empty() {
                        return Some(text);
                    }
                }
            }
        }
        None
    }
}

#[cfg(not(windows))]
mod imp {
    use super::{ExeMeta, WindowProcess};

    pub struct ComGuard;
    impl ComGuard {
        pub fn init() -> Self {
            Self
        }
    }

    pub fn enum_windows() -> Vec<WindowProcess> {
        Vec::new()
    }

    pub fn read_exe_meta(_path: &str) -> ExeMeta {
        ExeMeta::default()
    }
}

/// Enumerates visible user-session windows and returns cached PNG icons and
/// human-readable executable descriptions for all provided and discovered paths.
#[tauri::command]
pub async fn procs_enrich(cache: State<'_, Arc<Cache>>, paths: Vec<String>) -> Result<EnrichedProcesses, String> {
    let cache = Arc::clone(cache.inner());
    tokio::task::spawn_blocking(move || enrich_sync(&cache, paths))
        .await
        .map_err(|e| e.to_string())
}

fn enrich_sync(cache: &Cache, paths: Vec<String>) -> EnrichedProcesses {
    let _com = imp::ComGuard::init();
    let windows = imp::enum_windows();
    let mut meta = HashMap::new();

    for path in paths.into_iter().chain(windows.iter().map(|w| w.path.clone())) {
        if path.is_empty() {
            continue;
        }
        let key = path.to_lowercase();
        if meta.contains_key(&key) {
            continue;
        }
        let entry = match cache.get(&key) {
            Some(cached) => cached,
            None => {
                let fresh = imp::read_exe_meta(&path);
                cache.insert(key.clone(), fresh.clone());
                fresh
            }
        };
        meta.insert(key, entry);
    }

    EnrichedProcesses { windows, meta }
}

#[cfg(test)]
mod tests {
    use super::{enrich_sync, rgba_to_png_data_url, Cache};
    use base64::Engine;

    #[test]
    fn encodes_rgba_pixels_as_valid_png_data_url() {
        // 2x2 opaque/semi-transparent pixels.
        let rgba = [
            255, 0, 0, 255, 0, 255, 0, 255,
            0, 0, 255, 128, 255, 255, 255, 0,
        ];
        let uri = rgba_to_png_data_url(2, 2, &rgba).expect("png uri");
        let b64 = uri.strip_prefix("data:image/png;base64,").expect("data uri prefix");
        let bytes = base64::engine::general_purpose::STANDARD.decode(b64).expect("base64");
        assert!(bytes.starts_with(b"\x89PNG\r\n\x1a\n"));

        let decoder = png::Decoder::new(std::io::Cursor::new(bytes));
        let reader = decoder.read_info().expect("valid png");
        assert_eq!(reader.info().width, 2);
        assert_eq!(reader.info().height, 2);
    }

    #[cfg(windows)]
    #[test]
    fn extracts_icon_and_caches_by_path() {
        let explorer = format!(
            r"{}\explorer.exe",
            std::env::var("SystemRoot").unwrap_or_else(|_| r"C:\Windows".to_string())
        );
        let cache = Cache::default();
        let first = enrich_sync(&cache, vec![explorer.clone()]);
        let key = explorer.to_lowercase();
        let entry = first.meta.get(&key).expect("explorer meta");
        let icon = entry.icon.as_deref().expect("explorer icon");
        assert!(icon.starts_with("data:image/png;base64,"));
        assert!(entry.description.as_deref().is_some_and(|d| !d.is_empty()));

        // Second lookup hits the cache and returns the identical data URL.
        let second = enrich_sync(&cache, vec![explorer]);
        assert_eq!(second.meta.get(&key).and_then(|e| e.icon.as_deref()), Some(icon));
    }
}
