// No console window next to the app in release builds.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

//! The shell of Astra's window: a tray icon, lazy WebView2 windows for the
//! main UI and toasts, one running copy, start at login, updates, the old
//! tray's autostart cleanup, a Rust background client that keeps the tray and
//! notifications alive with zero WebView2 processes, and a pass-through bridge
//! for the main page while it is open.

mod bg;
mod bridge;
mod clipboard;
mod deeplink;
mod legacy;
mod prefs;
mod procs;
mod toasts;
mod tray;
mod update;

use std::sync::Arc;
use tauri::{Manager, RunEvent, WindowEvent};
use tauri_plugin_autostart::MacosLauncher;

/// Started at login, the app stays in the tray until asked for.
const HIDDEN_FLAG: &str = "--hidden";

fn main() {
    let argv: Vec<String> = std::env::args().collect();
    let initial_deeplink = deeplink::extract_from_argv(&argv);
    let hidden = argv.iter().skip(1).any(|arg| arg == HIDDEN_FLAG) && initial_deeplink.is_none();

    let app = tauri::Builder::default()
        // Register deep-link queue before single-instance so an early handoff
        // from a second copy can never race with .setup().
        .manage(deeplink::Pending::new(initial_deeplink))
        // Must be the first plugin: a second copy hands over and exits
        // before anything else of it starts.
        .plugin(tauri_plugin_single_instance::init(|app, args, _cwd| {
            tray::show_window(app);
            if let Some(url) = deeplink::extract_from_argv(&args) {
                if let Some(pending) = app.try_state::<deeplink::Pending>() {
                    pending.deliver(app, url);
                }
            }
        }))
        .plugin(tauri_plugin_autostart::init(
            MacosLauncher::LaunchAgent,
            Some(vec![HIDDEN_FLAG]),
        ))
        // Shows the report for support in the file manager.
        .plugin(tauri_plugin_opener::init())
        // Native OS notifications (with action buttons) when chosen or as fallback.
        .plugin(tauri_plugin_notification::init())
        // New versions from GitHub releases, through update.rs: the page
        // never calls the plugin itself.
        .plugin(tauri_plugin_updater::Builder::new().build())
        .plugin(
            tauri_plugin_window_state::Builder::default()
                .with_state_flags(tray::remembered())
                // The toast window is placed anew for every toast.
                .with_denylist(&[toasts::LABEL])
                .build(),
        )
        .invoke_handler(tauri::generate_handler![
            bridge::daemon_send,
            bridge::daemon_status,
            bridge::daemon_retry,
            clipboard::clipboard_read,
            deeplink::deeplink_take,
            prefs::shell_prefs_get,
            prefs::shell_prefs_set,
            procs::procs_enrich,
            tray::main_show,
            toasts::toasts_native,
            toasts::toasts_place,
            toasts::screen_busy,
            legacy::legacy_tray_autostart,
            legacy::legacy_tray_autostart_off,
            update::update_check,
            update::update_download,
            update::update_install,
        ])
        .setup(move |app| {
            let shell_prefs = prefs::Store::load(app.handle());
            let initial_prefs = shell_prefs.get();
            app.manage(shell_prefs);
            app.manage(tray::WindowLifecycle::default());
            app.manage(Arc::new(procs::Cache::default()));
            app.manage(update::Pending::default());

            tray::build(app.handle())?;
            toasts::init(app.handle(), &initial_prefs);

            // Start the page bridge only if the main window will exist now;
            // on `--hidden` with unload enabled, no WebView2 process starts.
            let create_main = !hidden || !initial_prefs.unload_in_tray;
            app.manage(bridge::start(app.handle().clone(), create_main));
            app.manage(bg::start(app.handle().clone()));

            if create_main {
                tray::create_main_window(app.handle(), !hidden);
            }
            Ok(())
        })
        .on_window_event(|window, event| match event {
            // Closing hides (and optionally unloads) to the tray; quitting is
            // the tray menu's job.
            WindowEvent::CloseRequested { api, .. } if window.label() == tray::WINDOW => {
                api.prevent_close();
                tray::hide_window(window.app_handle());
            }
            WindowEvent::Destroyed if window.label() == tray::WINDOW => {
                tray::on_main_destroyed(window.app_handle());
            }
            WindowEvent::Destroyed if window.label() == toasts::LABEL => {
                toasts::on_window_destroyed(window.app_handle());
            }
            _ => {}
        })
        .build(tauri::generate_context!())
        .expect("failed to build the Astra shell");

    app.run(|_app, event| {
        // Destroying all WebView2 windows to free VRAM/RAM must not terminate
        // the tray process; only explicit exit (tray "Выход" or updater) exits.
        if let RunEvent::ExitRequested { code: None, api, .. } = event {
            api.prevent_exit();
        }
    });
}
