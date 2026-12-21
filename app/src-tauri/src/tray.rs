//! The tray icon and the main window's lifecycle.
//!
//! The tray belongs to the app, not to the daemon: a service runs in session
//! zero and cannot draw. `bg.rs` maintains the daemon connection in Rust and
//! pushes icon, tooltip, and favourite servers straight here, so the tray
//! works even when no WebView2 window exists.

use std::sync::Mutex;
use std::time::Duration;

use serde::Deserialize;
use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuItem, Submenu};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::window::Color;
use tauri::{AppHandle, Emitter, Manager, WebviewUrl, WebviewWindow, WebviewWindowBuilder, Wry};
use tauri_plugin_window_state::{AppHandleExt, StateFlags};

use crate::{bg, bridge, deeplink, prefs, toasts, update};

const TRAY_ID: &str = "main";
pub const WINDOW: &str = "main";

/// Tells the page whether the window is on screen.
const EVENT_SHOWN: &str = "window://shown";

/// Keep the hidden WebView2 warm briefly after closing so an accidental close
/// reopens instantaneously, then destroy it to release VRAM and RAM. When a
/// full-screen program is active, unload immediately instead of waiting.
const UNLOAD_GRACE: Duration = Duration::from_secs(15);
const UNLOAD_POLL: Duration = Duration::from_secs(2);

// Initial Russian labels before the first daemon state arrives.
const LABEL_OPEN: &str = "Открыть";
const LABEL_TOGGLE: &str = "Включить VPN";
const LABEL_SERVER: &str = "Сервер";
const LABEL_QUIT: &str = "Выход";
const TOOLTIP: &str = "Astra";

// Drawn by app/scripts/icons.mjs.
const ICONS: &[(&str, &[u8])] = &[
    ("on", include_bytes!("../icons/tray/on.png")),
    ("off", include_bytes!("../icons/tray/off.png")),
    ("connecting", include_bytes!("../icons/tray/connecting.png")),
    ("connecting-dim", include_bytes!("../icons/tray/connecting-dim.png")),
    ("problem", include_bytes!("../icons/tray/problem.png")),
    ("down", include_bytes!("../icons/tray/down.png")),
    ("blocked", include_bytes!("../icons/tray/blocked.png")),
];

fn icon(name: &str) -> Option<Image<'static>> {
    let bytes = ICONS.iter().find(|(known, _)| *known == name)?.1;
    Image::from_bytes(bytes).ok()
}

/// The menu items whose text changes with the state.
pub struct Items {
    open: MenuItem<Wry>,
    toggle: MenuItem<Wry>,
    server: Submenu<Wry>,
    quit: MenuItem<Wry>,
    /// What the server submenu shows now, so it is rebuilt only on change.
    servers: Mutex<Vec<ServerItem>>,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum LifecyclePhase {
    Idle,
    Creating,
    Destroying,
}

#[derive(Debug)]
struct LifecycleState {
    generation: u64,
    phase: LifecyclePhase,
    reopen_after_destroy: bool,
    show_after_create: bool,
}

impl Default for LifecycleState {
    fn default() -> Self {
        Self {
            generation: 0,
            phase: LifecyclePhase::Idle,
            reopen_after_destroy: false,
            show_after_create: false,
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum ShowAction {
    ShowExisting,
    CreateNow,
    Deferred,
}

/// Coordinates lazy creation, hide-to-tray grace timers, and safe destruction
/// of the main WebView2 window under a single lock so hide/unload/show races
/// cannot destroy a newly opened window or drop a reopen request.
#[derive(Default)]
pub struct WindowLifecycle {
    state: Mutex<LifecycleState>,
}

impl WindowLifecycle {
    fn bump(&self) -> u64 {
        let mut st = self.state.lock().unwrap();
        st.generation += 1;
        st.generation
    }

    fn current(&self) -> u64 {
        self.state.lock().unwrap().generation
    }

    fn begin_show(&self, has_existing: bool) -> ShowAction {
        let mut st = self.state.lock().unwrap();
        st.generation += 1;
        match st.phase {
            LifecyclePhase::Destroying => {
                st.reopen_after_destroy = true;
                ShowAction::Deferred
            }
            LifecyclePhase::Creating => {
                st.show_after_create = true;
                ShowAction::Deferred
            }
            LifecyclePhase::Idle => {
                if has_existing {
                    ShowAction::ShowExisting
                } else {
                    st.phase = LifecyclePhase::Creating;
                    st.show_after_create = true;
                    ShowAction::CreateNow
                }
            }
        }
    }

    fn begin_create(&self, show: bool) -> bool {
        let mut st = self.state.lock().unwrap();
        if st.phase != LifecyclePhase::Idle {
            return false;
        }
        st.phase = LifecyclePhase::Creating;
        st.show_after_create = show;
        true
    }

    fn finish_create(&self, ok: bool) -> bool {
        let mut st = self.state.lock().unwrap();
        st.phase = LifecyclePhase::Idle;
        let show = std::mem::take(&mut st.show_after_create);
        ok && show
    }

    fn begin_unload(&self, token: u64) -> bool {
        let mut st = self.state.lock().unwrap();
        if st.generation != token || st.phase != LifecyclePhase::Idle {
            return false;
        }
        st.phase = LifecyclePhase::Destroying;
        st.reopen_after_destroy = false;
        true
    }

    fn finish_destroy(&self) -> bool {
        let mut st = self.state.lock().unwrap();
        st.phase = LifecyclePhase::Idle;
        std::mem::take(&mut st.reopen_after_destroy)
    }
}

/// Optional browser arguments shared by every WebView2 window in this process.
/// WebView2 rejects a second controller whose arguments differ from the first.
pub fn browser_args() -> Option<String> {
    std::env::var("STRELKA_WEBVIEW_ARGS")
        .ok()
        .filter(|args| !args.trim().is_empty())
}

/// Tells WebView2 whether the window is actually visible and lowers its memory
/// target while hidden. Tauri's `window.hide()` only hides the parent Win32
/// HWND, leaving `ICoreWebView2Controller.IsVisible` true and keeping GPU
/// surfaces and caches hot in VRAM.
#[cfg(windows)]
pub fn set_webview_active(window: &WebviewWindow, active: bool) {
    let _ = window.with_webview(move |wv| {
        use webview2_com::Microsoft::Web::WebView2::Win32::{
            ICoreWebView2_19, COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW,
            COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL,
        };
        use windows::core::Interface;

        let controller = wv.controller();
        // SAFETY: `with_webview` runs on the WebView2 UI thread and hands out
        // valid COM pointers owned by the live controller.
        unsafe {
            let _ = controller.SetIsVisible(active);
            if let Ok(core) = controller.CoreWebView2() {
                if let Ok(wv19) = core.cast::<ICoreWebView2_19>() {
                    let level = if active {
                        COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL
                    } else {
                        COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW
                    };
                    let _ = wv19.SetMemoryUsageTargetLevel(level);
                }
            }
        }
    });
}

#[cfg(not(windows))]
pub fn set_webview_active(_window: &WebviewWindow, _active: bool) {}

/// Takes the icon off the taskbar and puts it back. The updater takes it
/// down before the installer starts: the process then ends without the
/// cleanup that would remove it, and Windows would keep a dead icon until
/// the mouse passes over it.
pub fn set_visible(app: &AppHandle, visible: bool) {
    if let Some(tray) = app.tray_by_id(TRAY_ID) {
        let _ = tray.set_visible(visible);
    }
}

pub fn build(app: &AppHandle) -> tauri::Result<()> {
    let open = MenuItem::with_id(app, "open", LABEL_OPEN, true, None::<&str>)?;
    // Disabled until the background daemon client receives the first state.
    let toggle = MenuItem::with_id(app, "toggle", LABEL_TOGGLE, false, None::<&str>)?;
    let server = Submenu::with_id(app, "server", LABEL_SERVER, false)?;
    let quit = MenuItem::with_id(app, "quit", LABEL_QUIT, true, None::<&str>)?;
    let menu = Menu::with_items(app, &[&open, &toggle, &server, &quit])?;

    let mut tray = TrayIconBuilder::with_id(TRAY_ID)
        .tooltip(TOOLTIP)
        .menu(&menu)
        // Left click is for the window; the menu is on the right button.
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            "open" => show_window(app),
            "toggle" => {
                if let Some(bg) = bg::handle(app) {
                    bg.toggle_vpn();
                }
            }
            // The only way to quit: closing the window merely hides/unloads it.
            "quit" => app.exit(0),
            id => {
                if let Some(server) = id.strip_prefix("server:") {
                    if let Some(bg) = bg::handle(app) {
                        bg.select_server(server.to_string());
                    }
                }
            }
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                toggle_window(tray.app_handle());
            }
        });
    if let Some(image) = icon("off") {
        tray = tray.icon(image);
    }
    tray.build(app)?;

    app.manage(Items {
        open,
        toggle,
        server,
        quit,
        servers: Mutex::new(Vec::new()),
    });
    Ok(())
}

/// Lets the page or toast window bring the main window up. Async so window
/// creation never runs synchronously inside a WebView2 IPC callback.
#[tauri::command]
pub async fn main_show(app: AppHandle) {
    show_window(&app);
}

/// True when the main window exists and is currently visible on screen.
pub fn is_main_visible(app: &AppHandle) -> bool {
    app.get_webview_window(WINDOW)
        .is_some_and(|w| w.is_visible().unwrap_or(false) && !w.is_minimized().unwrap_or(false))
}

fn present_window(app: &AppHandle, window: &WebviewWindow) {
    set_webview_active(window, true);
    let _ = window.unminimize();
    let _ = window.show();
    let _ = window.set_focus();
    let _ = app.emit_to(WINDOW, EVENT_SHOWN, true);
}

/// Creates the main WebView2 window during `.setup()` (restoring saved geometry
/// via `tauri-plugin-window-state`'s `on_window_ready` hook).
pub fn create_main_window(app: &AppHandle, show: bool) -> Option<WebviewWindow> {
    if let Some(existing) = app.get_webview_window(WINDOW) {
        if show {
            present_window(app, &existing);
        }
        return Some(existing);
    }
    if let Some(life) = app.try_state::<WindowLifecycle>() {
        if !life.begin_create(show) {
            return None;
        }
    }
    build_main_window(app, show)
}

fn build_main_window(app: &AppHandle, initial_show: bool) -> Option<WebviewWindow> {
    if let Some(existing) = app.get_webview_window(WINDOW) {
        let should_show = app
            .try_state::<WindowLifecycle>()
            .map(|l| l.finish_create(true))
            .unwrap_or(initial_show);
        if should_show {
            present_window(app, &existing);
        }
        return Some(existing);
    }
    if let Some(bridge) = app.try_state::<bridge::Bridge>() {
        bridge.set_active(true);
    }

    let bg_color = match app.try_state::<prefs::Store>().map(|s| s.get().theme) {
        Some(ref t) if t == "light" => Color(0xf4, 0xf5, 0xf7, 0xff),
        _ => Color(0x0f, 0x12, 0x16, 0xff),
    };

    let mut builder = WebviewWindowBuilder::new(app, WINDOW, WebviewUrl::App("index.html".into()))
        .title("Astra")
        .inner_size(960.0, 640.0)
        .min_inner_size(820.0, 560.0)
        .center()
        .decorations(false)
        .shadow(true)
        .visible(false)
        .background_color(bg_color);

    if let Some(args) = browser_args() {
        builder = builder.additional_browser_args(&args);
    }

    match builder.build() {
        Ok(window) => {
            let should_show = app
                .try_state::<WindowLifecycle>()
                .map(|l| l.finish_create(true))
                .unwrap_or(initial_show);
            if should_show {
                present_window(app, &window);
            } else {
                set_webview_active(&window, false);
            }
            Some(window)
        }
        Err(err) => {
            eprintln!("main window: {err}");
            if let Some(life) = app.try_state::<WindowLifecycle>() {
                let _ = life.finish_create(false);
            }
            // Only deactivate the bridge when no live main window exists.
            if app.get_webview_window(WINDOW).is_none() {
                if let Some(bridge) = app.try_state::<bridge::Bridge>() {
                    bridge.set_active(false);
                }
            }
            None
        }
    }
}

pub fn show_window(app: &AppHandle) {
    let action = if let Some(life) = app.try_state::<WindowLifecycle>() {
        life.begin_show(app.get_webview_window(WINDOW).is_some())
    } else if app.get_webview_window(WINDOW).is_some() {
        ShowAction::ShowExisting
    } else {
        ShowAction::CreateNow
    };

    match action {
        ShowAction::Deferred => {}
        ShowAction::ShowExisting => {
            if let Some(window) = app.get_webview_window(WINDOW) {
                present_window(app, &window);
            } else {
                // Window disappeared between checks; retry creation cleanly.
                let handle = app.clone();
                tauri::async_runtime::spawn(async move {
                    show_window(&handle);
                });
            }
        }
        ShowAction::CreateNow => {
            // Always create WebView2 off the caller's thread so WebView2 IPC
            // handlers and window/tray callbacks can never deadlock on Windows.
            let handle = app.clone();
            tauri::async_runtime::spawn(async move {
                let _ = build_main_window(&handle, true);
            });
        }
    }
}

/// What is remembered about the window between runs. Not VISIBLE: whether
/// the window shows at start is decided by `--hidden`, not by the last run.
pub fn remembered() -> StateFlags {
    StateFlags::SIZE | StateFlags::POSITION | StateFlags::MAXIMIZED
}

pub fn hide_window(app: &AppHandle) {
    let Some(window) = app.get_webview_window(WINDOW) else {
        return;
    };
    // The plugin writes its file only when the app exits, and this app
    // usually ends with the user's session, without a chance to exit.
    // Hiding is the moment the user is done with the window: save now.
    let _ = app.save_window_state(remembered());
    let _ = app.emit_to(WINDOW, EVENT_SHOWN, false);
    set_webview_active(&window, false);
    let _ = window.hide();

    let unload = app
        .try_state::<prefs::Store>()
        .map(|s| s.get().unload_in_tray)
        .unwrap_or(true);
    if unload {
        schedule_unload(app);
    }
}

/// Called from `main.rs` when `WindowEvent::Destroyed` fires for `"main"`.
pub fn on_main_destroyed(app: &AppHandle) {
    let reopen = app
        .try_state::<WindowLifecycle>()
        .is_some_and(|life| life.finish_destroy());
    if reopen {
        // Defer reopening until after `WindowEvent::Destroyed` finishes tearing
        // down old window listeners and runtime entries for label `"main"`.
        let handle = app.clone();
        tauri::async_runtime::spawn(async move {
            show_window(&handle);
        });
    }
}

/// Reacts to the user toggling "Unload window in tray" in Settings.
pub fn on_unload_pref_changed(app: &AppHandle, unload: bool) {
    if let Some(life) = app.try_state::<WindowLifecycle>() {
        life.bump();
    }
    if unload && !is_main_visible(app) && app.get_webview_window(WINDOW).is_some() {
        schedule_unload(app);
    }
}

fn schedule_unload(app: &AppHandle) {
    let Some(life) = app.try_state::<WindowLifecycle>() else {
        return;
    };
    let token = life.bump();
    let handle = app.clone();
    tauri::async_runtime::spawn(async move {
        let deadline = tokio::time::Instant::now() + UNLOAD_GRACE;
        loop {
            let still_same = handle
                .try_state::<WindowLifecycle>()
                .is_some_and(|l| l.current() == token);
            if !still_same {
                return;
            }
            let pref_on = handle
                .try_state::<prefs::Store>()
                .map(|s| s.get().unload_in_tray)
                .unwrap_or(true);
            if !pref_on || is_main_visible(&handle) {
                return;
            }
            let busy = handle
                .try_state::<update::Pending>()
                .is_some_and(|u| u.is_busy());
            if !busy && (toasts::screen_busy() || tokio::time::Instant::now() >= deadline) {
                unload_main(&handle, token);
                return;
            }
            tokio::time::sleep(UNLOAD_POLL).await;
        }
    });
}

fn unload_main(app: &AppHandle, token: u64) {
    let Some(life) = app.try_state::<WindowLifecycle>() else {
        return;
    };
    if is_main_visible(app) || app.try_state::<update::Pending>().is_some_and(|u| u.is_busy()) {
        return;
    }
    let Some(window) = app.get_webview_window(WINDOW) else {
        return;
    };
    if !life.begin_unload(token) {
        return;
    }
    if let Some(pending) = app.try_state::<deeplink::Pending>() {
        pending.reset();
    }
    if let Some(bridge) = app.try_state::<bridge::Bridge>() {
        bridge.set_active(false);
    }
    if window.destroy().is_err() {
        let reopen = life.finish_destroy();
        if app.get_webview_window(WINDOW).is_some() {
            if let Some(bridge) = app.try_state::<bridge::Bridge>() {
                bridge.set_active(true);
            }
        }
        if reopen {
            show_window(app);
        }
    }
    toasts::maybe_unload(app);
}

fn toggle_window(app: &AppHandle) {
    if is_main_visible(app) {
        hide_window(app);
    } else {
        show_window(app);
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Labels {
    pub open: String,
    pub toggle: String,
    pub server: String,
    pub no_favorites: String,
    pub quit: String,
}

/// One line of the "Сервер" submenu: a favourite, ticked when selected.
#[derive(Deserialize, Clone, Debug, PartialEq, Eq)]
pub struct ServerItem {
    pub id: String,
    pub label: String,
    pub checked: bool,
}

/// Updates the tray icon, tooltip, and menu directly from the Rust daemon
/// state (`bg.rs`).
pub fn apply(
    app: &AppHandle,
    icon_name: &str,
    tooltip: &str,
    labels: Labels,
    can_toggle: bool,
    servers: Vec<ServerItem>,
) {
    let Some(items) = app.try_state::<Items>() else {
        return;
    };
    if let Some(tray) = app.tray_by_id(TRAY_ID) {
        if let Some(image) = self::icon(icon_name) {
            let _ = tray.set_icon(Some(image));
        }
        let _ = tray.set_tooltip(Some(tooltip));
    }
    let _ = items.open.set_text(labels.open);
    let _ = items.toggle.set_text(labels.toggle);
    let _ = items.toggle.set_enabled(can_toggle);
    let _ = items.server.set_text(labels.server);
    let _ = items.server.set_enabled(can_toggle);
    let _ = items.quit.set_text(labels.quit);
    set_servers(app, &items, servers, &labels.no_favorites);
}

/// Rebuilds the submenu when its lines changed. Menus have no "replace all",
/// so the old lines go and the new ones come.
fn set_servers(app: &AppHandle, items: &Items, servers: Vec<ServerItem>, empty: &str) {
    let Ok(mut shown) = items.servers.lock() else {
        return;
    };
    let fresh = items
        .server
        .items()
        .map(|list| list.is_empty())
        .unwrap_or(true);
    if *shown == servers && !fresh {
        return;
    }
    if let Ok(old) = items.server.items() {
        for item in old {
            let _ = items.server.remove(&item);
        }
    }
    if servers.is_empty() {
        if let Ok(line) = MenuItem::with_id(app, "server-none", empty, false, None::<&str>) {
            let _ = items.server.append(&line);
        }
    }
    for s in &servers {
        let id = format!("server:{}", s.id);
        if let Ok(line) = CheckMenuItem::with_id(app, id, &s.label, true, s.checked, None::<&str>) {
            let _ = items.server.append(&line);
        }
    }
    *shown = servers;
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn show_cancels_pending_unload_and_blocks_concurrent_create() {
        let life = WindowLifecycle::default();
        let token = life.bump();
        assert_eq!(life.begin_show(true), ShowAction::ShowExisting);
        assert!(!life.begin_unload(token));

        assert_eq!(life.begin_show(false), ShowAction::CreateNow);
        // Second show while creation is in flight must defer instead of building twice.
        assert_eq!(life.begin_show(false), ShowAction::Deferred);
        assert!(life.finish_create(true));
        assert_eq!(life.begin_show(true), ShowAction::ShowExisting);
    }

    #[test]
    fn show_during_destroy_defers_and_reopens_once() {
        let life = WindowLifecycle::default();
        let token = life.bump();
        assert!(life.begin_unload(token));
        assert_eq!(life.begin_show(false), ShowAction::Deferred);
        assert!(life.finish_destroy());
        // Consumed once: subsequent destroy does not spuriously reopen.
        assert!(!life.finish_destroy());
    }

    #[test]
    fn show_during_hidden_create_promotes_window_to_visible() {
        let life = WindowLifecycle::default();
        assert!(life.begin_create(false));
        assert!(!life.begin_create(true));
        assert_eq!(life.begin_show(false), ShowAction::Deferred);
        assert!(life.finish_create(true));
    }
}
