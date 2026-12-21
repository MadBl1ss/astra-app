//! The bridge between the page and the daemon's channel.
//!
//! It knows the transport of the protocol (one JSON object per line over
//! a named pipe or a unix socket) and nothing of the protocol itself. Lines
//! from the page go to the daemon as they are, lines from the daemon go to
//! the page as `daemon://line` events, and matching answers to requests is
//! done in TypeScript. When the channel drops, the bridge reconnects with a
//! growing pause and reports each change as a `daemon://status` event.

use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::Serialize;
use tauri::{AppHandle, Emitter, State};
use tokio::io::{AsyncBufReadExt, AsyncRead, AsyncWrite, AsyncWriteExt, BufReader};
use tokio::sync::mpsc;
use tokio::time;

const EVENT_LINE: &str = "daemon://line";
const EVENT_STATUS: &str = "daemon://status";

/// The pause before the next attempt doubles from MIN up to MAX: a daemon
/// that is restarting is found at once, one that is gone is not hammered.
const PAUSE_MIN: Duration = Duration::from_millis(250);
const PAUSE_MAX: Duration = Duration::from_secs(5);

/// Overrides the channel, like strelkactl's --pipe.
const ENV_CHANNEL: &str = "STRELKA_PIPE";

#[derive(Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Status {
    /// The first attempt, or one the user asked for, is under way.
    Connecting,
    Connected,
    Disconnected,
}

enum Command {
    Line(String),
    Retry,
    SetActive(bool),
}

pub struct Bridge {
    commands: mpsc::UnboundedSender<Command>,
    status: Arc<Mutex<Status>>,
}

impl Bridge {
    /// Connects or disconnects the page's daemon pipe. While no main window
    /// exists the bridge stays idle so the daemon does not stream state to
    /// an unloaded page.
    pub fn set_active(&self, active: bool) {
        let _ = self.commands.send(Command::SetActive(active));
    }
}

pub fn start(app: AppHandle, initial_active: bool) -> Bridge {
    let (commands, inbox) = mpsc::unbounded_channel();
    let status = Arc::new(Mutex::new(if initial_active {
        Status::Connecting
    } else {
        Status::Disconnected
    }));
    tauri::async_runtime::spawn(run(app, status.clone(), inbox, initial_active));
    Bridge { commands, status }
}

/// Sends one line to the daemon. Fails at once when there is no connection:
/// the page then rejects the request instead of waiting for a timeout.
#[tauri::command]
pub fn daemon_send(bridge: State<'_, Bridge>, line: String) -> Result<(), &'static str> {
    if *bridge.status.lock().unwrap() != Status::Connected {
        return Err("disconnected");
    }
    bridge
        .commands
        .send(Command::Line(line))
        .map_err(|_| "disconnected")
}

/// The page asks once after it starts listening: the bridge may have
/// connected before the page existed, and events are not replayed.
#[tauri::command]
pub fn daemon_status(bridge: State<'_, Bridge>) -> Status {
    *bridge.status.lock().unwrap()
}

/// "Try now": cuts the current pause short.
#[tauri::command]
pub fn daemon_retry(bridge: State<'_, Bridge>) {
    let _ = bridge.commands.send(Command::Retry);
}

fn set_status(app: &AppHandle, shared: &Mutex<Status>, status: Status) {
    {
        let mut current = shared.lock().unwrap();
        if *current == status {
            return;
        }
        *current = status;
    }
    let _ = app.emit(EVENT_STATUS, status);
}

async fn run(
    app: AppHandle,
    status: Arc<Mutex<Status>>,
    mut inbox: mpsc::UnboundedReceiver<Command>,
    mut active: bool,
) {
    let address = address();
    let mut pause = PAUSE_MIN;
    loop {
        if !active {
            set_status(&app, &status, Status::Disconnected);
            loop {
                match inbox.recv().await {
                    Some(Command::SetActive(true)) => {
                        active = true;
                        pause = PAUSE_MIN;
                        set_status(&app, &status, Status::Connecting);
                        break;
                    }
                    Some(Command::SetActive(false)) | Some(Command::Line(_)) | Some(Command::Retry) => {}
                    None => return,
                }
            }
        }

        if let Ok(stream) = connect(&address).await {
            set_status(&app, &status, Status::Connected);
            pause = PAUSE_MIN;
            match pump(&app, stream, &mut inbox).await {
                PumpOutcome::Reconnect => {}
                PumpOutcome::Deactivate => {
                    active = false;
                    continue;
                }
                PumpOutcome::Shutdown => return,
            }
        }
        set_status(&app, &status, Status::Disconnected);

        // Wait out the pause. Lines that were queued for the lost connection
        // are dropped: the page has already failed those requests.
        let sleep = time::sleep(pause);
        tokio::pin!(sleep);
        loop {
            tokio::select! {
                _ = &mut sleep => break,
                command = inbox.recv() => match command {
                    Some(Command::Retry) => {
                        set_status(&app, &status, Status::Connecting);
                        break;
                    }
                    Some(Command::SetActive(false)) => {
                        active = false;
                        break;
                    }
                    Some(Command::SetActive(true)) => {}
                    Some(Command::Line(_)) => {}
                    None => return,
                },
            }
        }
        pause = (pause * 2).min(PAUSE_MAX);
    }
}

enum PumpOutcome {
    Reconnect,
    Deactivate,
    Shutdown,
}

/// Carries lines both ways until the connection ends, the window unloads, or
/// the app itself shuts down.
async fn pump<S>(app: &AppHandle, stream: S, inbox: &mut mpsc::UnboundedReceiver<Command>) -> PumpOutcome
where
    S: AsyncRead + AsyncWrite,
{
    let (reader, mut writer) = tokio::io::split(stream);
    let mut lines = BufReader::new(reader).lines();
    loop {
        tokio::select! {
            line = lines.next_line() => match line {
                Ok(Some(line)) => {
                    let _ = app.emit(EVENT_LINE, line);
                }
                // The daemon closed the channel or it broke.
                _ => return PumpOutcome::Reconnect,
            },
            command = inbox.recv() => match command {
                Some(Command::Line(mut line)) => {
                    line.push('\n');
                    if writer.write_all(line.as_bytes()).await.is_err() {
                        return PumpOutcome::Reconnect;
                    }
                }
                Some(Command::SetActive(false)) => return PumpOutcome::Deactivate,
                Some(Command::SetActive(true)) | Some(Command::Retry) => {}
                None => return PumpOutcome::Shutdown,
            },
        }
    }
}

/// The channel name. A development build talks to a daemon started with
/// `strelkad run`, whose channel is "strelka-dev", so that it never touches
/// an installed service; a release build talks to the installed one.
fn channel() -> String {
    match std::env::var(ENV_CHANNEL) {
        Ok(name) if !name.is_empty() => name,
        _ if cfg!(debug_assertions) => "strelka-dev".into(),
        _ => default_channel().into(),
    }
}

#[cfg(windows)]
fn default_channel() -> &'static str {
    "strelka"
}

#[cfg(windows)]
pub(crate) fn address() -> String {
    format!(r"\\.\pipe\{}", channel())
}

#[cfg(windows)]
pub(crate) async fn connect(address: &str) -> std::io::Result<tokio::net::windows::named_pipe::NamedPipeClient> {
    use tokio::net::windows::named_pipe::ClientOptions;

    // All instances of the pipe are taken for a moment while the daemon
    // makes the next one; that is not "no daemon".
    const ERROR_PIPE_BUSY: i32 = 231;
    const BUSY_TRIES: u32 = 20;

    let mut tries = 0;
    loop {
        match ClientOptions::new().open(address) {
            Ok(client) if installed_channel() => {
                server_is_a_service(&client)?;
                return Ok(client);
            }
            Ok(client) => return Ok(client),
            Err(err) if err.raw_os_error() == Some(ERROR_PIPE_BUSY) && tries < BUSY_TRIES => {
                tries += 1;
                time::sleep(Duration::from_millis(50)).await;
            }
            Err(err) => return Err(err),
        }
    }
}

/// Whether this is the installed service's channel: a release build with no
/// override. Only that one is checked for who is on the other end - a
/// developer's `strelkad run` is a process of their own.
#[cfg(windows)]
fn installed_channel() -> bool {
    !cfg!(debug_assertions) && std::env::var(ENV_CHANNEL).map_or(true, |name| name.is_empty())
}

/// Anyone logged on may create an instance of the pipe (the right to write
/// to it includes that), and while the real service is stopped - during an
/// update - a program could take the name and pose as it. Comparing the
/// server's path is out of reach: a user may not open a process of SYSTEM.
/// Its session is not: services live in session 0, and no user's program
/// can run there.
#[cfg(windows)]
fn server_is_a_service(client: &tokio::net::windows::named_pipe::NamedPipeClient) -> std::io::Result<()> {
    use std::os::windows::io::AsRawHandle;
    use windows::Win32::Foundation::HANDLE;
    use windows::Win32::System::Pipes::GetNamedPipeServerSessionId;

    let mut session = u32::MAX;
    unsafe { GetNamedPipeServerSessionId(HANDLE(client.as_raw_handle()), &mut session) }
        .map_err(|err| std::io::Error::other(format!("pipe server session: {err}")))?;
    if session != 0 {
        eprintln!("bridge: the channel is served from session {session}, not by the service; not connecting");
        return Err(std::io::Error::new(std::io::ErrorKind::PermissionDenied, "not the service"));
    }
    Ok(())
}

#[cfg(all(test, windows))]
mod tests {
    use tokio::net::windows::named_pipe::{ClientOptions, ServerOptions};

    /// A server in the test's own session - which is where an impostor
    /// would sit - is refused. The service's side (session 0) can only be
    /// seen with the installed service.
    #[tokio::test]
    async fn a_server_in_a_user_session_is_not_the_service() {
        let name = format!(r"\\.\pipe\strelka-test-{}", std::process::id());
        let server = ServerOptions::new().first_pipe_instance(true).create(&name).unwrap();
        let client = ClientOptions::new().open(&name).unwrap();
        let err = super::server_is_a_service(&client).unwrap_err();
        assert_eq!(err.kind(), std::io::ErrorKind::PermissionDenied);
        drop(server);
    }
}

#[cfg(unix)]
fn default_channel() -> &'static str {
    "/run/strelka/strelkad.sock"
}

/// The same rule as core/internal/ipc: a name with a slash is a path, a
/// short name is a socket in the temporary directory.
#[cfg(unix)]
pub(crate) fn address() -> String {
    let name = channel();
    if name.contains('/') {
        return name;
    }
    std::env::temp_dir()
        .join(format!("{name}.sock"))
        .to_string_lossy()
        .into_owned()
}

#[cfg(unix)]
pub(crate) async fn connect(address: &str) -> std::io::Result<tokio::net::UnixStream> {
    tokio::net::UnixStream::connect(address).await
}
