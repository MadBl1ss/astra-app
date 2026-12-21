//! Toast notifications owned by the Rust shell so alerts work even when the
//! main WebView2 window is unloaded in the tray.
//!
//! Two backends:
//! - Astra's own frameless, transparent, non-activating toast window
//!   (`index.html?window=toasts`), created lazily when a card arrives and
//!   destroyed shortly after the last card disappears (so it holds 0 RAM and
//!   0 VRAM while idle).
//! - System notifications (`tauri-plugin-notification`) with action buttons
//!   and click-to-open, used when the user enables "Системные уведомления" or
//!   when the custom toast window fails to build.

use std::collections::HashMap;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Emitter, Listener, Manager, WebviewUrl, WebviewWindow, WebviewWindowBuilder};
use tauri_plugin_notification::{Action, ActionType, NotificationExt};

use crate::bg::{self, DaemonToast, ToastAction};
use crate::{prefs, tray};

pub const LABEL: &str = "toasts";

/// Logical pixels, the stack's width with room for the cards' shadow.
const WIDTH: f64 = 360.0;

const SHOW_MS: u64 = 6_000;
const MAX_CARDS: usize = 3;
const MAX_ACTIONS: usize = 2;
const BUSY_POLL: Duration = Duration::from_secs(2);
const UNLOAD_DELAY: Duration = Duration::from_millis(500);

const EVENT_SHOW: &str = "toasts://show";
const EVENT_READY: &str = "toasts://ready";
const EVENT_ACTION: &str = "toasts://action";
const EVENT_HOVER: &str = "toasts://hover";
const EVENT_NOTICE: &str = "daemon://notice";

const ACTION_FAILED_TITLE: &str = "Не получилось";

// ---- Wire payloads shared with ToastWindow.svelte ----

#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct Card {
    pub id: String,
    pub severity: String,
    pub title: String,
    pub body: String,
    pub actions: Vec<ToastAction>,
    pub sticky: bool,
    pub at: u64,
    pub rev: u32,
}

#[derive(Clone, Debug, Default, Serialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ToastView {
    pub cards: Vec<Card>,
    pub more: usize,
}

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct ShowPayload {
    view: ToastView,
    theme: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ActionPayload {
    id: String,
    action: String,
}

// ---- Pure toast state machine (mirrors app/src/lib/toasts.ts) ----

#[derive(Clone, Debug, Default)]
struct State {
    shown: Vec<Card>,
    waiting: Vec<Card>,
    paused_at: Option<u64>,
}

impl State {
    fn is_empty(&self) -> bool {
        self.shown.is_empty()
    }

    fn receive(&mut self, t: DaemonToast, now: u64, busy: bool) -> bool {
        if t.close {
            return self.dismiss(&t.id);
        }
        if let Some(pos) = self.shown.iter().position(|c| c.id == t.id) {
            let rev = self.shown[pos].rev + 1;
            self.shown[pos] = make_card(t, now, rev);
            return true;
        }
        if let Some(pos) = self.waiting.iter().position(|c| c.id == t.id) {
            let rev = self.waiting[pos].rev + 1;
            self.waiting[pos] = make_card(t, now, rev);
            return true;
        }
        if busy && t.severity != "critical" {
            self.waiting.push(make_card(t, now, 0));
        } else {
            self.shown.push(make_card(t, now, 0));
        }
        true
    }

    fn dismiss(&mut self, id: &str) -> bool {
        let before = (self.shown.len(), self.waiting.len());
        self.shown.retain(|c| c.id != id);
        self.waiting.retain(|c| c.id != id);
        (self.shown.len(), self.waiting.len()) != before
    }

    fn release(&mut self, now: u64) -> bool {
        let Some(mut last) = self.waiting.pop() else {
            return false;
        };
        self.waiting.clear();
        last.at = now;
        self.shown.push(last);
        true
    }

    fn hover(&mut self, on: bool, now: u64) -> bool {
        if on {
            if self.paused_at.is_none() {
                self.paused_at = Some(now);
                return true;
            }
            return false;
        }
        let Some(paused_at) = self.paused_at.take() else {
            return false;
        };
        let paused = now.saturating_sub(paused_at);
        for c in &mut self.shown {
            c.at = c.at.saturating_add(paused);
        }
        true
    }

    fn expire(&mut self, now: u64) -> bool {
        if self.paused_at.is_some() {
            return false;
        }
        let before = self.shown.len();
        self.shown
            .retain(|c| c.sticky || now.saturating_sub(c.at) < SHOW_MS);
        self.shown.len() != before
    }

    fn next_expiry(&self, now: u64) -> Option<u64> {
        if self.paused_at.is_some() {
            return None;
        }
        let mut soonest: Option<u64> = None;
        for c in &self.shown {
            if c.sticky {
                continue;
            }
            let left = c.at.saturating_add(SHOW_MS).saturating_sub(now);
            soonest = Some(match soonest {
                Some(cur) => cur.min(left),
                None => left,
            });
        }
        soonest
    }

    fn view(&self) -> ToastView {
        let mut ranked: Vec<(usize, &Card)> = self.shown.iter().enumerate().collect();
        ranked.sort_by(|(ia, ca), (ib, cb)| {
            let crit_a = ca.severity == "critical";
            let crit_b = cb.severity == "critical";
            crit_b.cmp(&crit_a).then_with(|| ib.cmp(ia))
        });
        ranked.truncate(MAX_CARDS);
        ranked.sort_by_key(|(idx, _)| *idx);
        let cards: Vec<Card> = ranked.into_iter().map(|(_, c)| c.clone()).collect();
        let more = self.shown.len().saturating_sub(cards.len());
        ToastView { cards, more }
    }
}

fn make_card(t: DaemonToast, now: u64, rev: u32) -> Card {
    let sticky = t.sticky || t.severity == "critical";
    let actions = t.actions.into_iter().take(MAX_ACTIONS).collect();
    Card {
        id: t.id,
        severity: t.severity,
        title: t.title,
        body: t.body,
        actions,
        sticky,
        at: now,
        rev,
    }
}

fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

// ---- Managed ToastCenter ----

struct Inner {
    state: State,
    quiet_fullscreen: bool,
    system_pref: bool,
    native_failed: bool,
    theme: String,
    /// Cards already dispatched to system notifications (`card_id -> rev`).
    told: HashMap<String, u32>,
    /// Maps system notification numeric id -> toast card id for action dispatch.
    sys_ids: HashMap<i32, String>,
    next_sys_id: i32,
    local_seq: u64,
    polling_busy: bool,
}

pub struct Center {
    inner: Mutex<Inner>,
    expire_gen: AtomicU64,
    unload_gen: AtomicU64,
}

impl Center {
    fn new(system_pref: bool, theme: String) -> Self {
        Self {
            inner: Mutex::new(Inner {
                state: State::default(),
                quiet_fullscreen: true,
                system_pref,
                native_failed: false,
                theme,
                told: HashMap::new(),
                sys_ids: HashMap::new(),
                next_sys_id: 1,
                local_seq: 0,
                polling_busy: false,
            }),
            expire_gen: AtomicU64::new(0),
            unload_gen: AtomicU64::new(0),
        }
    }
}

/// Registers the toast center and its Tauri/notification listeners without
/// creating any WebView2 window yet.
pub fn init(app: &AppHandle, initial_prefs: &prefs::ShellPrefs) {
    app.manage(Center::new(
        initial_prefs.use_system_toasts(),
        initial_prefs.theme.clone(),
    ));

    // Events coming from the lazily created `toasts` WebView window.
    let h_ready = app.clone();
    app.listen(EVENT_READY, move |_| {
        emit_to_window(&h_ready);
    });

    let h_action = app.clone();
    app.listen(EVENT_ACTION, move |event| {
        if let Ok(payload) = serde_json::from_str::<ActionPayload>(event.payload()) {
            if payload.action == "more" {
                tray::show_window(&h_action);
            } else {
                act(&h_action, &payload.id, &payload.action);
            }
        }
    });

    let h_hover = app.clone();
    app.listen(EVENT_HOVER, move |event| {
        if let Ok(on) = serde_json::from_str::<bool>(event.payload()) {
            hover(&h_hover, on);
        }
    });

    // Clicks and action buttons on native OS notifications.
    let h_sys = app.clone();
    let _ = app.notification().on_action(move |performed| {
        let notif_id = performed.notification().map(|n| n.id());
        let toast_id = notif_id.and_then(|nid| {
            h_sys.try_state::<Center>().and_then(|c| {
                c.inner
                    .lock()
                    .ok()
                    .and_then(|inner| inner.sys_ids.get(&nid).cloned())
            })
        });
        let action_id = performed.action_id();
        if action_id == "tap" {
            tray::show_window(&h_sys);
            if let Some(id) = toast_id {
                dismiss(&h_sys, &id);
            }
            return;
        }
        if let Some(id) = toast_id {
            act(&h_sys, &id, action_id);
        } else if action_id == "open" {
            tray::show_window(&h_sys);
        }
    });
}

pub fn set_quiet_fullscreen(app: &AppHandle, quiet: bool) {
    if let Some(center) = app.try_state::<Center>() {
        if let Ok(mut inner) = center.inner.lock() {
            inner.quiet_fullscreen = quiet;
        }
    }
}

pub fn on_prefs_changed(app: &AppHandle, system_toasts: bool, theme: &str) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let changed = {
        let Ok(mut inner) = center.inner.lock() else {
            return;
        };
        let dirty = inner.system_pref != system_toasts || inner.theme != theme;
        inner.system_pref = system_toasts;
        inner.theme = theme.to_string();
        dirty
    };
    if changed {
        sync(app);
    }
}

pub fn receive(app: &AppHandle, toast: DaemonToast) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let quiet = center
        .inner
        .lock()
        .map(|i| i.quiet_fullscreen)
        .unwrap_or(true);
    let busy = !toast.close && toast.severity != "critical" && quiet && screen_busy();
    let changed = {
        let Ok(mut inner) = center.inner.lock() else {
            return;
        };
        inner.state.receive(toast, now_ms(), busy)
    };
    if changed {
        sync(app);
    }
}

pub fn on_action_failed(app: &AppHandle, body: &str) {
    if tray::is_main_visible(app) {
        let _ = app.emit(EVENT_NOTICE, body.to_string());
        return;
    }
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let id = {
        let Ok(mut inner) = center.inner.lock() else {
            return;
        };
        inner.local_seq += 1;
        format!("local-{}", inner.local_seq)
    };
    receive(
        app,
        DaemonToast {
            id,
            severity: "problem".into(),
            title: ACTION_FAILED_TITLE.into(),
            body: body.to_string(),
            actions: Vec::new(),
            sticky: false,
            close: false,
        },
    );
}

fn dismiss(app: &AppHandle, id: &str) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let changed = center
        .inner
        .lock()
        .map(|mut i| i.state.dismiss(id))
        .unwrap_or(false);
    if changed {
        sync(app);
    }
}

fn hover(app: &AppHandle, on: bool) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let changed = center
        .inner
        .lock()
        .map(|mut i| i.state.hover(on, now_ms()))
        .unwrap_or(false);
    if changed {
        schedule_expiry(app);
    }
}

fn act(app: &AppHandle, id: &str, action: &str) {
    dismiss(app, id);
    if action == "dismiss" {
        return;
    }
    if action == "open" {
        tray::show_window(app);
        return;
    }
    if let Some(bg) = bg::handle(app) {
        bg.incident_action(id.to_string(), action.to_string());
    }
}

fn sync(app: &AppHandle) {
    schedule_expiry(app);
    ensure_busy_poll(app);

    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let (use_system, has_cards, theme, view) = {
        let Ok(inner) = center.inner.lock() else {
            return;
        };
        let view = inner.state.view();
        let has_cards = !view.cards.is_empty() || view.more > 0;
        let use_system = inner.system_pref || inner.native_failed;
        (use_system, has_cards, inner.theme.clone(), view)
    };

    if use_system {
        // Hide/unload any existing custom toast window if user switched to system toasts.
        if let Some(window) = app.get_webview_window(LABEL) {
            hide(&window);
            schedule_window_unload(app);
        }
        send_system_notifications(app);
        return;
    }

    // Clear `told` tracking while using custom window mode.
    if let Ok(mut inner) = center.inner.lock() {
        inner.told.clear();
    }

    if !has_cards {
        if app.get_webview_window(LABEL).is_some() {
            let _ = app.emit_to(
                LABEL,
                EVENT_SHOW,
                ShowPayload {
                    view: ToastView::default(),
                    theme,
                },
            );
            schedule_window_unload(app);
        }
        return;
    }

    // Cancel any pending teardown of the toast window since a card is active.
    center.unload_gen.fetch_add(1, Ordering::SeqCst);

    if app.get_webview_window(LABEL).is_none() && !build_window(app) {
        if let Ok(mut inner) = center.inner.lock() {
            inner.native_failed = true;
        }
        send_system_notifications(app);
        return;
    }

    let _ = app.emit_to(LABEL, EVENT_SHOW, ShowPayload { view, theme });
}

fn emit_to_window(app: &AppHandle) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let payload = {
        let Ok(inner) = center.inner.lock() else {
            return;
        };
        let view = if inner.system_pref || inner.native_failed {
            ToastView::default()
        } else {
            inner.state.view()
        };
        ShowPayload {
            view,
            theme: inner.theme.clone(),
        }
    };
    let _ = app.emit_to(LABEL, EVENT_SHOW, payload);
}

fn send_system_notifications(app: &AppHandle) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let to_send: Vec<(i32, Card)> = {
        let Ok(mut inner) = center.inner.lock() else {
            return;
        };
        let shown = inner.state.shown.clone();
        inner
            .told
            .retain(|id, _| shown.iter().any(|c| &c.id == id));
        let mut out = Vec::new();
        for card in shown {
            if inner.told.get(&card.id).copied() == Some(card.rev) {
                continue;
            }
            inner.told.insert(card.id.clone(), card.rev);
            let nid = inner.next_sys_id;
            inner.next_sys_id = inner.next_sys_id.wrapping_add(1).max(1);
            if inner.sys_ids.len() > 64 {
                inner.sys_ids.clear();
            }
            inner.sys_ids.insert(nid, card.id.clone());
            out.push((nid, card));
        }
        out
    };

    for (nid, card) in to_send {
        let mut builder = app
            .notification()
            .builder()
            .id(nid)
            .title(&card.title)
            .body(&card.body);
        if !card.actions.is_empty() {
            let type_id = format!("toast-{nid}");
            let actions: Vec<Action> = card
                .actions
                .iter()
                .map(|a| Action::builder(a.id.clone(), a.label.clone()).build())
                .collect();
            let _ = app
                .notification()
                .register_action_types(vec![ActionType::builder(type_id.clone()).actions(actions).build()]);
            builder = builder.action_type_id(type_id);
        }
        let _ = builder.show();
    }
}

fn schedule_expiry(app: &AppHandle) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let token = center.expire_gen.fetch_add(1, Ordering::SeqCst) + 1;
    let ms = center
        .inner
        .lock()
        .ok()
        .and_then(|i| i.state.next_expiry(now_ms()));
    let Some(ms) = ms else {
        return;
    };
    let handle = app.clone();
    tauri::async_runtime::spawn(async move {
        tokio::time::sleep(Duration::from_millis(ms + 10)).await;
        let Some(center) = handle.try_state::<Center>() else {
            return;
        };
        if center.expire_gen.load(Ordering::SeqCst) != token {
            return;
        }
        let changed = center
            .inner
            .lock()
            .map(|mut i| i.state.expire(now_ms()))
            .unwrap_or(false);
        if changed {
            sync(&handle);
        }
    });
}

fn ensure_busy_poll(app: &AppHandle) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let should_start = {
        let Ok(mut inner) = center.inner.lock() else {
            return;
        };
        if inner.state.waiting.is_empty() || inner.polling_busy {
            false
        } else {
            inner.polling_busy = true;
            true
        }
    };
    if !should_start {
        return;
    }
    let handle = app.clone();
    tauri::async_runtime::spawn(async move {
        loop {
            tokio::time::sleep(BUSY_POLL).await;
            let Some(center) = handle.try_state::<Center>() else {
                return;
            };
            let empty = center
                .inner
                .lock()
                .map(|i| i.state.waiting.is_empty())
                .unwrap_or(true);
            if empty {
                if let Ok(mut inner) = center.inner.lock() {
                    inner.polling_busy = false;
                }
                return;
            }
            if !screen_busy() {
                let released = {
                    let Ok(mut inner) = center.inner.lock() else {
                        return;
                    };
                    inner.polling_busy = false;
                    inner.state.release(now_ms())
                };
                if released {
                    sync(&handle);
                }
                return;
            }
        }
    });
}

/// Destroys the toast window if no cards are visible, releasing its renderer
/// process and GPU surface.
pub fn maybe_unload(app: &AppHandle) {
    let empty = app
        .try_state::<Center>()
        .and_then(|c| c.inner.lock().ok().map(|i| i.state.is_empty()))
        .unwrap_or(true);
    if empty {
        if let Some(window) = app.get_webview_window(LABEL) {
            let _ = window.destroy();
        }
    }
}

fn schedule_window_unload(app: &AppHandle) {
    let Some(center) = app.try_state::<Center>() else {
        return;
    };
    let token = center.unload_gen.fetch_add(1, Ordering::SeqCst) + 1;
    let handle = app.clone();
    tauri::async_runtime::spawn(async move {
        tokio::time::sleep(UNLOAD_DELAY).await;
        let Some(center) = handle.try_state::<Center>() else {
            return;
        };
        if center.unload_gen.load(Ordering::SeqCst) != token {
            return;
        }
        maybe_unload(&handle);
    });
}

/// Lazily builds the frameless transparent toast window.
fn build_window(app: &AppHandle) -> bool {
    let mut builder = WebviewWindowBuilder::new(
        app,
        LABEL,
        WebviewUrl::App("index.html?window=toasts".into()),
    );
    if let Some(args) = tray::browser_args(app) {
        builder = builder.additional_browser_args(&args);
    }
    let built = builder
        .title("Astra")
        .decorations(false)
        .transparent(true)
        // Windows 11 would outline the transparent rectangle; the cards
        // draw their own shadow.
        .shadow(false)
        .always_on_top(true)
        .skip_taskbar(true)
        .resizable(false)
        .focused(false)
        .focusable(false)
        .visible(false)
        .inner_size(WIDTH, 120.0)
        .build();
    match built {
        Ok(window) => {
            no_activate(&window);
            true
        }
        Err(err) => {
            eprintln!("toast window: {err}");
            false
        }
    }
}

/// Whether Astra's own toast window is available (has not failed to build).
#[tauri::command]
pub fn toasts_native(center: tauri::State<'_, Center>) -> bool {
    center
        .inner
        .lock()
        .map(|i| !i.native_failed)
        .unwrap_or(true)
}

/// Puts the window in the corner with the given height (logical pixels) and
/// shows it, or hides it for 0 (and schedules teardown when no cards remain).
#[tauri::command]
pub fn toasts_place(app: AppHandle, height: f64) {
    let Some(window) = app.get_webview_window(LABEL) else {
        return;
    };
    if height <= 0.0 {
        hide(&window);
        schedule_window_unload(&app);
        return;
    }
    let Ok(Some(monitor)) = app.primary_monitor() else {
        return;
    };
    let scale = monitor.scale_factor();
    let area = monitor.work_area();
    let w = (WIDTH * scale).round() as i32;
    let h = (height * scale).round() as i32;
    let x = area.position.x + area.size.width as i32 - w;
    let y = area.position.y + area.size.height as i32 - h;
    tray::set_webview_active(&window, true);
    show_at(&window, x, y, w, h);
}

/// Whether a full-screen program (a game, a presentation, a film) is in
/// front: then toasts that are not critical wait, and hidden main windows
/// unload immediately.
#[tauri::command]
pub fn screen_busy() -> bool {
    #[cfg(windows)]
    {
        use windows::Win32::UI::Shell::{
            SHQueryUserNotificationState, QUNS_BUSY, QUNS_PRESENTATION_MODE,
            QUNS_RUNNING_D3D_FULL_SCREEN,
        };
        // SAFETY: a plain query with no arguments.
        match unsafe { SHQueryUserNotificationState() } {
            Ok(state) => {
                state == QUNS_BUSY
                    || state == QUNS_RUNNING_D3D_FULL_SCREEN
                    || state == QUNS_PRESENTATION_MODE
            }
            Err(_) => false,
        }
    }
    #[cfg(not(windows))]
    false
}

#[cfg(windows)]
fn no_activate(window: &WebviewWindow) {
    use windows::Win32::UI::WindowsAndMessaging::{
        GetWindowLongPtrW, SetWindowLongPtrW, GWL_EXSTYLE, WS_EX_APPWINDOW, WS_EX_NOACTIVATE,
        WS_EX_TOOLWINDOW,
    };
    let Ok(hwnd) = window.hwnd() else {
        return;
    };
    // SAFETY: the handle belongs to a live window of this process.
    unsafe {
        let ex = GetWindowLongPtrW(hwnd, GWL_EXSTYLE);
        let ex = (ex | (WS_EX_NOACTIVATE.0 | WS_EX_TOOLWINDOW.0) as isize)
            & !(WS_EX_APPWINDOW.0 as isize);
        SetWindowLongPtrW(hwnd, GWL_EXSTYLE, ex);
    }
}

#[cfg(not(windows))]
fn no_activate(_: &WebviewWindow) {}

/// Shows, moves and sizes the window in one call that does not activate it.
/// Tauri's show() would: it is ShowWindow(SW_SHOW).
#[cfg(windows)]
fn show_at(window: &WebviewWindow, x: i32, y: i32, w: i32, h: i32) {
    use windows::Win32::UI::WindowsAndMessaging::{
        SetWindowPos, HWND_TOPMOST, SWP_NOACTIVATE, SWP_SHOWWINDOW,
    };
    let Ok(hwnd) = window.hwnd() else {
        return;
    };
    // SAFETY: the handle belongs to a live window of this process.
    unsafe {
        let _ = SetWindowPos(
            hwnd,
            Some(HWND_TOPMOST),
            x,
            y,
            w,
            h,
            SWP_NOACTIVATE | SWP_SHOWWINDOW,
        );
    }
}

#[cfg(not(windows))]
fn show_at(window: &WebviewWindow, x: i32, y: i32, w: i32, h: i32) {
    use tauri::{PhysicalPosition, PhysicalSize};
    let _ = window.set_size(PhysicalSize::new(w as u32, h as u32));
    let _ = window.set_position(PhysicalPosition::new(x, y));
    let _ = window.show();
}

#[cfg(windows)]
fn hide(window: &WebviewWindow) {
    use windows::Win32::UI::WindowsAndMessaging::{ShowWindow, SW_HIDE};
    tray::set_webview_active(window, false);
    if let Ok(hwnd) = window.hwnd() {
        // SAFETY: the handle belongs to a live window of this process.
        unsafe {
            let _ = ShowWindow(hwnd, SW_HIDE);
        }
    }
}

#[cfg(not(windows))]
fn hide(window: &WebviewWindow) {
    let _ = window.hide();
}

#[cfg(test)]
mod tests {
    use super::*;

    fn toast(id: &str, severity: &str) -> DaemonToast {
        DaemonToast {
            id: id.into(),
            severity: severity.into(),
            title: format!("Title {id}"),
            body: format!("Body {id}"),
            actions: vec![
                ToastAction {
                    id: "retry".into(),
                    label: "Retry".into(),
                },
                ToastAction {
                    id: "open".into(),
                    label: "Open".into(),
                },
                ToastAction {
                    id: "extra".into(),
                    label: "Dropped".into(),
                },
            ],
            sticky: false,
            close: false,
        }
    }

    #[test]
    fn queues_non_critical_while_busy_and_releases_newest() {
        let mut st = State::default();
        st.receive(toast("a", "problem"), 1000, true);
        st.receive(toast("b", "info"), 2000, true);
        st.receive(toast("c", "critical"), 3000, true);
        assert_eq!(st.shown.len(), 1);
        assert_eq!(st.shown[0].id, "c");
        assert!(st.shown[0].sticky);
        assert_eq!(st.shown[0].actions.len(), MAX_ACTIONS);
        assert_eq!(st.waiting.len(), 2);

        assert!(st.release(5000));
        assert!(st.waiting.is_empty());
        assert_eq!(st.shown.len(), 2);
        assert_eq!(st.shown[1].id, "b");
        assert_eq!(st.shown[1].at, 5000);
    }

    #[test]
    fn replaces_by_id_and_expires_after_hover_pause() {
        let mut st = State::default();
        st.receive(toast("a", "problem"), 1000, false);
        st.receive(toast("a", "info"), 2000, false);
        assert_eq!(st.shown.len(), 1);
        assert_eq!(st.shown[0].rev, 1);

        st.hover(true, 4000);
        assert_eq!(st.next_expiry(5000), None);
        assert!(!st.expire(20_000));

        st.hover(false, 7000);
        // Paused for 3000 ms, so card at 2000 ms shifted to 5000 ms -> expires at 11000 ms.
        assert_eq!(st.next_expiry(8000), Some(3000));
        assert!(!st.expire(10_999));
        assert!(st.expire(11_000));
        assert!(st.shown.is_empty());
    }

    #[test]
    fn view_prioritizes_critical_and_preserves_arrival_order() {
        let mut st = State::default();
        st.receive(toast("1", "critical"), 1, false);
        st.receive(toast("2", "info"), 2, false);
        st.receive(toast("3", "problem"), 3, false);
        st.receive(toast("4", "info"), 4, false);
        let view = st.view();
        let ids: Vec<&str> = view.cards.iter().map(|c| c.id.as_str()).collect();
        assert_eq!(ids, vec!["1", "3", "4"]);
        assert_eq!(view.more, 1);
    }
}
