mod account;
#[cfg(feature = "desktop")]
mod desktop;
#[cfg(feature = "desktop")]
mod session_microphone;
#[cfg(feature = "desktop")]
mod share;
#[cfg(feature = "desktop")]
mod workbench;

use quietdesk_core::{PairingKey, account::AccountBridge, messages::Hello, tls, viewer};
use serde::Deserialize;
use serde_json::json;
use std::error::Error;
use std::io::{self, BufRead, IsTerminal, Read};
use std::time::{Duration, Instant};

type Result<T> = std::result::Result<T, Box<dyn Error>>;

const USAGE: &str = "\
QuietDesk for Linux

  quietdesk --version
  quietdesk lan probe HOST PORT
  quietdesk account server HTTPS_URL [CERT_SHA256]
  quietdesk account login USERNAME
  quietdesk account status
  quietdesk account logout

LAN probe reads a pairing code from stdin and checks the host handshake.
Account login reads a password and an optional second line with the TOTP.
Pipe secrets on stdin to keep them out of process arguments and terminal echo.";

#[derive(Deserialize)]
struct Version {
    version: String,
    build: u64,
}

fn version() -> Version {
    serde_json::from_str(include_str!("../../../version.json"))
        .expect("valid repository version.json")
}

fn secret(input: &mut impl BufRead, limit: u64) -> Result<String> {
    let mut value = String::new();
    input.take(limit + 2).read_line(&mut value)?;
    if value.ends_with('\n') {
        value.pop();
        if value.ends_with('\r') {
            value.pop();
        }
    }
    if value.len() as u64 > limit {
        return Err("Secret is too long".into());
    }
    Ok(value)
}

fn secret_input() -> Result<io::StdinLock<'static>> {
    if io::stdin().is_terminal() {
        return Err("Supply the secret on stdin from a pipe. See quietdesk --help.".into());
    }
    Ok(io::stdin().lock())
}

fn lan_probe(host: &str, port: &str) -> Result<()> {
    let port = port.parse::<u16>()?;
    if port == 0 {
        return Err("Port must be between 1 and 65535".into());
    }
    let code = secret(&mut secret_input()?, 256)?;
    let key = PairingKey::parse(&code)?;
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()?;
    runtime.block_on(async {
        let mut stream = tls::connect(host, port, &key).await?;
        let message = viewer::read_initial_hello(&mut stream).await?;
        let hello: Hello = message.read_json()?;
        println!(
            "{}",
            json!({"name": hello.name, "width": hello.width, "height": hello.height})
        );
        Ok(())
    })
}

#[derive(Deserialize)]
struct LoginState {
    phase: String,
    login: LoginProgress,
}

#[derive(Deserialize)]
struct LoginProgress {
    stage: String,
    #[serde(default)]
    message: String,
    error: Option<quietdesk_core::account::AccountBridgeError>,
}

fn login(bridge: &account::Bridge, username: &str, password: String, totp: String) -> Result<()> {
    bridge.request(
        "account.login.password",
        json!({ "username": username, "password": password, "totp": totp }),
    )?;
    let deadline = Instant::now() + Duration::from_secs(120);
    let mut stage = String::new();
    loop {
        let snapshot = bridge.request("account.state", json!({}))?;
        let state: LoginState = serde_json::from_value(snapshot)?;
        match state.phase.as_str() {
            "loggedIn" => {
                println!("Signed in");
                return Ok(());
            }
            "loggedOut" => {
                return Err(state
                    .login
                    .error
                    .map_or_else(
                        || "Sign-in was cancelled".into(),
                        |error| format!("{}: {}", error.code, error.message),
                    )
                    .into());
            }
            _ if state.login.stage != "waitingApproval" && Instant::now() >= deadline => {
                bridge.request("account.login.cancel", json!({}))?;
                return Err("Sign-in timed out".into());
            }
            _ => {}
        }
        if state.login.stage != stage {
            stage = state.login.stage;
            if !state.login.message.is_empty() {
                eprintln!("{}", state.login.message);
            }
        }
        std::thread::sleep(Duration::from_millis(250));
    }
}

fn run(args: &[&str]) -> Result<()> {
    match args {
        #[cfg(feature = "desktop")]
        [] | ["workbench"] => workbench::open()?,
        #[cfg(not(feature = "desktop"))]
        [] => run(&["--help"])?,
        ["--help"] | ["-h"] => {
            println!("{USAGE}");
            #[cfg(feature = "desktop")]
            println!(
                "\n  quietdesk [workbench]\n  quietdesk view --terminal-menu\n  quietdesk view [--microphone-source PIPEWIRE_SERIAL] [address HOST PORT | invite | account UUID]\n\n  quietdesk share [--session-microphone] [IP:PORT]\n\nAddress and invite read their pairing secret from stdin."
            );
        }
        ["--version"] => {
            let version = version();
            println!("QuietDesk {} ({})", version.version, version.build);
        }
        ["lan", "probe", host, port] => lan_probe(host, port)?,
        #[cfg(feature = "desktop")]
        ["share", args @ ..] => share::run(args)?,
        #[cfg(feature = "desktop")]
        ["view"] => workbench::open()?,
        #[cfg(feature = "desktop")]
        ["view", args @ ..] => desktop::run(args)?,
        #[cfg(feature = "desktop")]
        ["workbench-account-state"] => workbench::account_state()?,
        #[cfg(not(feature = "desktop"))]
        ["view" | "share", ..] => {
            return Err("This build contains the CLI only. Install the desktop package.".into());
        }
        ["account", "server", url] | ["account", "server", url, _] => {
            let fingerprint = args.get(3).unwrap_or(&"");
            let response = account::Bridge::open()?.request(
                "account.server.set",
                json!({ "url": url, "fingerprint": fingerprint }),
            )?;
            if response["needsPin"] == true {
                return Err(format!(
                    "Verify the server certificate SHA-256 independently, then repeat with the confirmed value. Presented fingerprint {}",
                    response["fingerprint"].as_str().ok_or("Missing certificate fingerprint")?,
                ).into());
            }
            println!(
                "{}",
                json!({"name": response["name"], "registration": response["registration"]})
            );
        }
        ["account", "login", username] => {
            let mut input = secret_input()?;
            let password = secret(&mut input, 512)?;
            let totp = secret(&mut input, 32)?;
            login(&account::Bridge::open()?, username, password, totp)?;
        }
        ["account", "status"] => {
            let state = account::Bridge::open()?.request("account.state", json!({}))?;
            println!(
                "{}",
                json!({
                    "phase": state["phase"],
                    "server": state["server"]["url"],
                    "account": state["account"],
                    "device": state["device"],
                })
            );
        }
        ["account", "logout"] => {
            account::Bridge::open()?.request("account.logout", json!({}))?;
            println!("Signed out");
        }
        _ => return Err("Invalid command. See quietdesk --help.".into()),
    }
    Ok(())
}

fn main() -> std::process::ExitCode {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    if let Err(error) = run(&args) {
        eprintln!("quietdesk: {error}");
        return std::process::ExitCode::FAILURE;
    }
    std::process::ExitCode::SUCCESS
}
