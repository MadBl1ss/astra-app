//! Permanent Rust-side daemon client that keeps the tray icon, menu and
//! notifications alive even when no WebView2 window exists.
//!
//! Uses its own connection to the daemon pipe, subscribed only to `state` and
//! `toast`. The main window's bridge (`bridge.rs`) connects separately while
//! the window is open, so the two never collide on JSON-RPC ids and zero
//! WebView2 processes are needed while Astra sits in the tray.

use std::collections::HashMap;
use std::time::Duration;

use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tauri::{AppHandle, Manager};
use tokio::io::{AsyncBufReadExt, AsyncRead, AsyncWrite, AsyncWriteExt, BufReader};
use tokio::sync::mpsc;
use tokio::time;

use crate::bridge;
use crate::toasts;
use crate::tray::{self, Labels, ServerItem};

const PROTO: u32 = 1;
const PAUSE_MIN: Duration = Duration::from_millis(250);
const PAUSE_MAX: Duration = Duration::from_secs(5);
const PULSE_INTERVAL: Duration = Duration::from_millis(700);

// Tray menu strings (Russian, matching app/src/lib/i18n/ru.ts).
const LABEL_OPEN: &str = "Открыть";
const LABEL_TURN_ON: &str = "Включить VPN";
const LABEL_TURN_OFF: &str = "Выключить VPN";
const LABEL_SERVER: &str = "Сервер";
const LABEL_NO_FAVORITES: &str = "Нет избранных: отметь звёздочкой в «Серверах»";
const LABEL_QUIT: &str = "Выход";
const TOOLTIP_NO_DAEMON: &str = "Astra: служба не отвечает";
const ERR_LINK: &str = "Служба не ответила. Попробуй ещё раз.";

enum Action {
    ToggleVpn,
    SelectServer(String),
    IncidentAction { id: String, action: String },
}

pub struct Background {
    actions: mpsc::UnboundedSender<Action>,
}

impl Background {
    pub fn toggle_vpn(&self) {
        let _ = self.actions.send(Action::ToggleVpn);
    }

    pub fn select_server(&self, id: String) {
        let _ = self.actions.send(Action::SelectServer(id));
    }

    pub fn incident_action(&self, id: String, action: String) {
        let _ = self.actions.send(Action::IncidentAction { id, action });
    }
}

pub fn start(app: AppHandle) -> Background {
    let (actions, inbox) = mpsc::unbounded_channel();
    tauri::async_runtime::spawn(run(app, inbox));
    Background { actions }
}

// ---- Daemon protocol subset ----

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DaemonState {
    pub proto: u32,
    pub vpn: VpnState,
    pub health: HealthState,
    pub guard: GuardState,
    pub server: SelectedServer,
    pub servers: Vec<Server>,
    pub settings: DaemonSettings,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct VpnState {
    pub desired: String,
    pub phase: String,
    pub route_sync: Option<String>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct HealthState {
    pub verdict: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct GuardState {
    pub enabled: bool,
    pub engaged: bool,
    pub blocking: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SelectedServer {
    pub selected: Option<String>,
    pub ping: Option<i64>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Server {
    pub id: String,
    pub name: String,
    pub favorite: bool,
    pub order: i64,
    pub ping: Option<i64>,
    pub alive: bool,
}

#[derive(Clone, Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DaemonSettings {
    #[serde(default = "default_true")]
    pub quiet_fullscreen: bool,
}

fn default_true() -> bool {
    true
}

impl Default for DaemonSettings {
    fn default() -> Self {
        Self {
            quiet_fullscreen: true,
        }
    }
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ToastAction {
    pub id: String,
    pub label: String,
}

#[derive(Clone, Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DaemonToast {
    pub id: String,
    #[serde(default)]
    pub severity: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub body: String,
    #[serde(default)]
    pub actions: Vec<ToastAction>,
    #[serde(default)]
    pub sticky: bool,
    #[serde(default)]
    pub close: bool,
}

// ---- Tray snapshot derivation (mirrors app/src/lib/view.ts + native.svelte.ts) ----

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct TrayView {
    pub icon: &'static str,
    pub tooltip: String,
    pub toggle_label: &'static str,
    pub can_toggle: bool,
    pub servers: Vec<ServerItem>,
}

impl TrayView {
    pub fn disconnected() -> Self {
        Self {
            icon: "problem",
            tooltip: TOOLTIP_NO_DAEMON.to_string(),
            toggle_label: LABEL_TURN_ON,
            can_toggle: false,
            servers: Vec::new(),
        }
    }
}

/// Strips Unicode regional-indicator flag emoji pairs from server names,
/// matching `displayName()` in `app/src/lib/view.ts`.
pub fn display_name(raw: &str) -> String {
    let chars: Vec<char> = raw.chars().collect();
    let mut out = String::with_capacity(raw.len());
    let mut i = 0;
    while i < chars.len() {
        let is_ri = |c: char| ('\u{1F1E6}'..='\u{1F1FF}').contains(&c);
        if i + 1 < chars.len() && is_ri(chars[i]) && is_ri(chars[i + 1]) {
            i += 2;
            while i < chars.len() && chars[i].is_whitespace() {
                i += 1;
            }
            continue;
        }
        out.push(chars[i]);
        i += 1;
    }
    let trimmed = out.trim();
    if trimmed.is_empty() {
        raw.to_string()
    } else {
        trimmed.to_string()
    }
}

pub fn derive_tray(state: Option<&DaemonState>) -> TrayView {
    let Some(s) = state else {
        return TrayView::disconnected();
    };
    if s.proto != 0 && s.proto != PROTO {
        return TrayView::disconnected();
    }

    let want_on = s.vpn.desired == "on";
    let guard_not_ready =
        !s.guard.blocking && !s.guard.engaged && s.guard.enabled && s.vpn.phase != "off";

    let (icon, word, tone_ok) = if s.guard.blocking {
        ("blocked", "Интернет закрыт", false)
    } else {
        match s.vpn.phase.as_str() {
            "off" => ("off", "Выключено", false),
            "starting" => ("connecting", "Подключение…", false),
            "stopping" => ("connecting", "Выключение…", false),
            "recovering" => ("connecting", "Перезапуск…", false),
            "failed" => ("down", "VPN не запускается", false),
            "on" => match s.vpn.route_sync.as_deref() {
                Some("applying") => ("connecting", "Переключение…", false),
                Some("failed") => ("problem", "Нет подтверждения", false),
                _ => match s.health.verdict.as_str() {
                    "ok" if guard_not_ready => ("problem", "VPN без Kill-switch", false),
                    "ok" => ("on", "Подключено", true),
                    "settling" => ("connecting", "Подключение…", false),
                    "degraded" => ("problem", "Соединение нестабильно", false),
                    "server_down" => ("problem", "Сервер не отвечает", false),
                    "all_servers_down" => ("down", "Серверы не отвечают", false),
                    "no_internet" => ("problem", "Нет интернета", false),
                    "no_network" => ("problem", "Нет сети", false),
                    "engine_recovering" => ("connecting", "Перезапуск…", false),
                    "engine_failed" => ("down", "VPN не запускается", false),
                    "helper_down" => ("problem", "Часть серверов недоступна", false),
                    _ => ("problem", "Подключено", false),
                },
            },
            _ => ("problem", "Выключено", false),
        }
    };

    let selected = s
        .server
        .selected
        .as_deref()
        .and_then(|id| s.servers.iter().find(|x| x.id == id));
    let detail = if s.vpn.phase == "off" {
        None
    } else {
        selected.map(|srv| {
            let name = display_name(&srv.name);
            match (tone_ok, s.server.ping) {
                (true, Some(ping)) => format!("{name} · {ping} мс"),
                _ => name,
            }
        })
    };

    let tooltip = match detail {
        Some(d) => format!("Astra: {word}\n{d}"),
        None => format!("Astra: {word}"),
    };

    let mut favs: Vec<&Server> = s.servers.iter().filter(|x| x.favorite).collect();
    favs.sort_by_key(|x| x.order);
    let servers = favs
        .into_iter()
        .map(|x| {
            let name = display_name(&x.name);
            let label = match (x.alive, x.ping) {
                (true, Some(ping)) => format!("{name} · {ping} мс"),
                _ => name,
            };
            ServerItem {
                id: x.id.clone(),
                label,
                checked: s.server.selected.as_deref() == Some(x.id.as_str()),
            }
        })
        .collect();

    TrayView {
        icon,
        tooltip,
        toggle_label: if want_on { LABEL_TURN_OFF } else { LABEL_TURN_ON },
        can_toggle: true,
        servers,
    }
}

fn apply_tray(app: &AppHandle, view: &TrayView, frame: &str) {
    tray::apply(
        app,
        frame,
        &view.tooltip,
        Labels {
            open: LABEL_OPEN.to_string(),
            toggle: view.toggle_label.to_string(),
            server: LABEL_SERVER.to_string(),
            no_favorites: LABEL_NO_FAVORITES.to_string(),
            quit: LABEL_QUIT.to_string(),
        },
        view.can_toggle,
        view.servers.clone(),
    );
}

// ---- Connection loop ----

struct BgState {
    desired_on: bool,
    quiet_fullscreen: bool,
    last_view: Option<TrayView>,
}

async fn run(app: AppHandle, mut inbox: mpsc::UnboundedReceiver<Action>) {
    let address = bridge::address();
    let mut state = BgState {
        desired_on: false,
        quiet_fullscreen: true,
        last_view: None,
    };
    let mut pause = PAUSE_MIN;

    loop {
        if let Ok(stream) = bridge::connect(&address).await {
            pause = PAUSE_MIN;
            if !pump(&app, stream, &mut state, &mut inbox).await {
                return;
            }
        }

        // Reflect disconnected state in the tray.
        let view = TrayView::disconnected();
        if state.last_view.as_ref() != Some(&view) {
            apply_tray(&app, &view, view.icon);
            state.last_view = Some(view);
        }

        let sleep = time::sleep(pause);
        tokio::pin!(sleep);
        loop {
            tokio::select! {
                _ = &mut sleep => break,
                action = inbox.recv() => match action {
                    Some(Action::ToggleVpn | Action::SelectServer(_) | Action::IncidentAction { .. }) => {
                        toasts::on_action_failed(&app, ERR_LINK);
                    }
                    None => return,
                }
            }
        }
        pause = (pause * 2).min(PAUSE_MAX);
    }
}

#[derive(Clone, Copy)]
enum PendingKind {
    Hello,
    Subscribe,
    Action,
}

async fn write_rpc<W: AsyncWrite + Unpin>(
    writer: &mut W,
    seq: &mut u64,
    pending: &mut HashMap<String, PendingKind>,
    kind: PendingKind,
    method: &str,
    params: Value,
) -> std::io::Result<()> {
    *seq += 1;
    let id = format!("bg-{}", *seq);
    pending.insert(id.clone(), kind);
    let mut line = serde_json::to_string(&json!({
        "jsonrpc": "2.0",
        "id": id,
        "method": method,
        "params": params,
    }))
    .unwrap_or_default();
    line.push('\n');
    writer.write_all(line.as_bytes()).await
}

async fn pump<S>(
    app: &AppHandle,
    stream: S,
    bg_state: &mut BgState,
    inbox: &mut mpsc::UnboundedReceiver<Action>,
) -> bool
where
    S: AsyncRead + AsyncWrite,
{
    let (reader, mut writer) = tokio::io::split(stream);
    let mut lines = BufReader::new(reader).lines();
    let mut seq = 0u64;
    let mut pending: HashMap<String, PendingKind> = HashMap::new();
    let mut pulsing = false;
    let mut dim = false;
    let mut pulse = time::interval(PULSE_INTERVAL);
    pulse.set_missed_tick_behavior(time::MissedTickBehavior::Skip);

    let version = app.package_info().version.to_string();
    if write_rpc(
        &mut writer,
        &mut seq,
        &mut pending,
        PendingKind::Hello,
        "hello",
        json!({ "client": "app", "version": version, "proto": PROTO }),
    )
    .await
    .is_err()
    {
        return true;
    }

    loop {
        tokio::select! {
            _ = pulse.tick(), if pulsing => {
                dim = !dim;
                if let Some(view) = bg_state.last_view.as_ref() {
                    if view.icon == "connecting" {
                        apply_tray(app, view, if dim { "connecting-dim" } else { "connecting" });
                    } else {
                        pulsing = false;
                    }
                }
            }
            line = lines.next_line() => match line {
                Ok(Some(line)) => {
                    let Ok(msg) = serde_json::from_str::<Value>(&line) else {
                        continue;
                    };
                    // Notification (no id, has method)
                    if msg.get("id").is_none_or(Value::is_null) {
                        if let Some(method) = msg.get("method").and_then(Value::as_str) {
                            match method {
                                "state" => {
                                    if let Some(params) = msg.get("params") {
                                        if let Ok(state) = serde_json::from_value::<DaemonState>(params.clone()) {
                                            let view = derive_tray(Some(&state));
                                            let quiet = state.settings.quiet_fullscreen;
                                            let desired_on = state.vpn.desired == "on";
                                            bg_state.desired_on = desired_on;
                                            bg_state.quiet_fullscreen = quiet;
                                            let changed = if bg_state.last_view.as_ref() != Some(&view) {
                                                bg_state.last_view = Some(view.clone());
                                                true
                                            } else {
                                                false
                                            };
                                            toasts::set_quiet_fullscreen(app, quiet);
                                            if changed {
                                                let should_pulse = view.icon == "connecting";
                                                if !should_pulse {
                                                    pulsing = false;
                                                    dim = false;
                                                } else if !pulsing {
                                                    pulsing = true;
                                                    dim = false;
                                                    pulse.reset();
                                                }
                                                let frame = if pulsing && dim { "connecting-dim" } else { view.icon };
                                                apply_tray(app, &view, frame);
                                            }
                                        }
                                    }
                                }
                                "toast" => {
                                    if let Some(params) = msg.get("params") {
                                        if let Ok(toast) = serde_json::from_value::<DaemonToast>(params.clone()) {
                                            toasts::receive(app, toast);
                                        }
                                    }
                                }
                                _ => {}
                            }
                        }
                        continue;
                    }

                    // Response (has id)
                    let id = match msg.get("id") {
                        Some(Value::String(s)) => s.clone(),
                        Some(v) => v.to_string(),
                        None => continue,
                    };
                    let Some(kind) = pending.remove(&id) else {
                        continue;
                    };
                    let err_msg = msg
                        .get("error")
                        .and_then(|e| e.get("message"))
                        .and_then(Value::as_str)
                        .map(str::to_owned);

                    match kind {
                        PendingKind::Hello => {
                            let proto = msg
                                .get("result")
                                .and_then(|r| r.get("proto"))
                                .and_then(Value::as_u64)
                                .unwrap_or(0) as u32;
                            if err_msg.is_some() || proto != PROTO {
                                // Protocol mismatch: stay connected silently so the tray
                                // reflects the problem and does not spin in a reconnect loop.
                                let view = TrayView::disconnected();
                                if bg_state.last_view.as_ref() != Some(&view) {
                                    apply_tray(app, &view, view.icon);
                                    bg_state.last_view = Some(view);
                                }
                                continue;
                            }
                            if write_rpc(
                                &mut writer,
                                &mut seq,
                                &mut pending,
                                PendingKind::Subscribe,
                                "state.subscribe",
                                json!({ "topics": ["state", "toast"] }),
                            )
                            .await
                            .is_err()
                            {
                                return true;
                            }
                        }
                        PendingKind::Subscribe => {}
                        PendingKind::Action => {
                            if let Some(body) = err_msg {
                                toasts::on_action_failed(app, &body);
                            }
                        }
                    }
                }
                _ => {
                    if pending.values().any(|k| matches!(k, PendingKind::Action)) {
                        toasts::on_action_failed(app, ERR_LINK);
                    }
                    return true;
                }
            },
            action = inbox.recv() => match action {
                Some(Action::ToggleVpn) => {
                    let method = if bg_state.desired_on { "vpn.stop" } else { "vpn.start" };
                    if write_rpc(&mut writer, &mut seq, &mut pending, PendingKind::Action, method, json!({}))
                        .await
                        .is_err()
                    {
                        toasts::on_action_failed(app, ERR_LINK);
                        return true;
                    }
                }
                Some(Action::SelectServer(id)) => {
                    if write_rpc(
                        &mut writer,
                        &mut seq,
                        &mut pending,
                        PendingKind::Action,
                        "server.select",
                        json!({ "id": id }),
                    )
                    .await
                    .is_err()
                    {
                        toasts::on_action_failed(app, ERR_LINK);
                        return true;
                    }
                }
                Some(Action::IncidentAction { id, action }) => {
                    if write_rpc(
                        &mut writer,
                        &mut seq,
                        &mut pending,
                        PendingKind::Action,
                        "incident.action",
                        json!({ "id": id, "action": action }),
                    )
                    .await
                    .is_err()
                    {
                        toasts::on_action_failed(app, ERR_LINK);
                        return true;
                    }
                }
                None => return false,
            }
        }
    }
}

pub fn handle(app: &AppHandle) -> Option<tauri::State<'_, Background>> {
    app.try_state::<Background>()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample_state() -> DaemonState {
        DaemonState {
            proto: PROTO,
            vpn: VpnState {
                desired: "on".into(),
                phase: "on".into(),
                route_sync: None,
            },
            health: HealthState {
                verdict: "ok".into(),
            },
            guard: GuardState {
                enabled: true,
                engaged: true,
                blocking: false,
            },
            server: SelectedServer {
                selected: Some("nl-1".into()),
                ping: Some(84),
            },
            servers: vec![
                Server {
                    id: "de-2".into(),
                    name: "🇩🇪 Германия 2".into(),
                    favorite: true,
                    order: 2,
                    ping: Some(120),
                    alive: true,
                },
                Server {
                    id: "nl-1".into(),
                    name: "🇳🇱 Нидерланды 1".into(),
                    favorite: true,
                    order: 1,
                    ping: Some(84),
                    alive: true,
                },
                Server {
                    id: "us-1".into(),
                    name: "🇺🇸 США".into(),
                    favorite: false,
                    order: 0,
                    ping: Some(190),
                    alive: true,
                },
            ],
            settings: DaemonSettings::default(),
        }
    }

    #[test]
    fn strips_flag_emoji_pairs_like_frontend() {
        assert_eq!(display_name("🇳🇱 Нидерланды 1"), "Нидерланды 1");
        assert_eq!(display_name("🇸🇪 [SW] KLEX"), "[SW] KLEX");
        assert_eq!(display_name("Plain Name"), "Plain Name");
        assert_eq!(display_name("🇳🇱"), "🇳🇱");
    }

    #[test]
    fn derives_connected_tray_with_sorted_favorites() {
        let s = sample_state();
        let view = derive_tray(Some(&s));
        assert_eq!(view.icon, "on");
        assert_eq!(view.tooltip, "Astra: Подключено\nНидерланды 1 · 84 мс");
        assert_eq!(view.toggle_label, "Выключить VPN");
        assert!(view.can_toggle);
        assert_eq!(view.servers.len(), 2);
        assert_eq!(view.servers[0].id, "nl-1");
        assert_eq!(view.servers[0].label, "Нидерланды 1 · 84 мс");
        assert!(view.servers[0].checked);
        assert_eq!(view.servers[1].id, "de-2");
        assert!(!view.servers[1].checked);
    }

    #[test]
    fn derives_blocked_and_connecting_and_off_states() {
        let mut s = sample_state();
        s.guard.blocking = true;
        let blocked = derive_tray(Some(&s));
        assert_eq!(blocked.icon, "blocked");
        assert_eq!(blocked.tooltip, "Astra: Интернет закрыт\nНидерланды 1");

        s.guard.blocking = false;
        s.vpn.phase = "starting".into();
        let starting = derive_tray(Some(&s));
        assert_eq!(starting.icon, "connecting");
        assert_eq!(starting.tooltip, "Astra: Подключение…\nНидерланды 1");

        s.vpn.phase = "off".into();
        s.vpn.desired = "off".into();
        let off = derive_tray(Some(&s));
        assert_eq!(off.icon, "off");
        assert_eq!(off.tooltip, "Astra: Выключено");
        assert_eq!(off.toggle_label, "Включить VPN");
    }

    #[test]
    fn derives_guard_not_ready_as_problem() {
        let mut s = sample_state();
        s.guard.enabled = true;
        s.guard.engaged = false;
        let view = derive_tray(Some(&s));
        assert_eq!(view.icon, "problem");
        assert_eq!(view.tooltip, "Astra: VPN без Kill-switch\nНидерланды 1");
    }

    #[test]
    fn derives_disconnected_when_no_state_or_proto_mismatch() {
        let none = derive_tray(None);
        assert_eq!(none.icon, "problem");
        assert!(!none.can_toggle);
        assert!(none.servers.is_empty());

        let mut s = sample_state();
        s.proto = 99;
        let wrong = derive_tray(Some(&s));
        assert!(!wrong.can_toggle);
    }

    #[test]
    fn deserializes_empty_profile_with_null_selected_server() {
        // Mirrors core/proto/testdata/fixtures/empty.json where `server.selected` is null.
        let raw = json!({
            "proto": 1,
            "version": "0.2.8",
            "rev": 1,
            "vpn": { "desired": "off", "phase": "off", "since": null, "mode": "rule" },
            "health": { "verdict": "settling" },
            "guard": { "enabled": true, "engaged": false, "blocking": false },
            "server": { "selected": null, "ping": null, "pingAt": null },
            "servers": [],
            "settings": { "quietFullscreen": false }
        });
        let state: DaemonState = serde_json::from_value(raw).expect("empty state must deserialize");
        assert_eq!(state.server.selected, None);
        assert!(!state.settings.quiet_fullscreen);

        let view = derive_tray(Some(&state));
        assert_eq!(view.icon, "off");
        assert_eq!(view.tooltip, "Astra: Выключено");
        assert_eq!(view.toggle_label, "Включить VPN");
        assert!(view.can_toggle);
        assert!(view.servers.is_empty());
    }
}
