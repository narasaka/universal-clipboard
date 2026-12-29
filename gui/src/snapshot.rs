use std::fs;
use std::path::Path;

use serde::Deserialize;

use crate::cli;

const DEFAULT_PORT: u16 = 8377;
const SERVICE: &str = "uclip.service";
const UPGRADE_TIMER: &str = "uclip-upgrade.timer";
const STATUS_TIMEOUT: &str = "5";

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Snapshot {
    pub installed: bool,
    pub starts_at_login: bool,
    pub updates_itself: bool,
    pub iphone: Option<Phone>,
    pub android: Option<Phone>,
    pub daemon: Option<Daemon>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Phone {
    pub wifi: bool,
    pub enabled: bool,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Daemon {
    pub device: String,
    pub stats: Stats,
    pub phones: Option<Phones>,
    pub sync_peers: Option<Vec<Peer>>,
}

#[derive(Clone, Copy, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Phones {
    pub iphone: bool,
    pub android: bool,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Stats {
    pub sent_count: u64,
    pub received_count: u64,
    pub last_sync_at: String,
    pub last_origin: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct Peer {
    pub host_name: String,
    pub address: String,
    pub os: String,
    pub reachable: bool,
}

#[derive(Deserialize)]
#[serde(default)]
struct Config {
    port: u16,
    iphone_enabled: Option<bool>,
    shortcuts_enabled: Option<bool>,
    android_enabled: bool,
}

impl Default for Config {
    fn default() -> Self {
        Config {
            port: DEFAULT_PORT,
            iphone_enabled: None,
            shortcuts_enabled: None,
            android_enabled: true,
        }
    }
}

impl Config {
    fn port(&self) -> u16 {
        if self.port == 0 {
            DEFAULT_PORT
        } else {
            self.port
        }
    }

    fn iphone_enabled(&self) -> bool {
        self.iphone_enabled
            .or(self.shortcuts_enabled)
            .unwrap_or(true)
    }
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct IPhoneSettings {
    wifi: bool,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct AndroidPairing {
    serial: String,
    address: String,
}

fn read_json<T: Default + for<'de> Deserialize<'de>>(path: &Path) -> T {
    fs::read(path)
        .ok()
        .and_then(|data| serde_json::from_slice(&data).ok())
        .unwrap_or_default()
}

fn enabled_units() -> Option<Vec<String>> {
    cli::run(
        Path::new("systemctl"),
        &[
            "--user",
            "show",
            "--property=Id,UnitFileState",
            SERVICE,
            UPGRADE_TIMER,
        ],
    )
    .ok()
    .map(|shown| enabled(&shown))
}

fn enabled(shown: &str) -> Vec<String> {
    shown
        .split("\n\n")
        .filter(|unit| unit.lines().any(|line| line == "UnitFileState=enabled"))
        .filter_map(|unit| unit.lines().find_map(|line| line.strip_prefix("Id=")))
        .map(str::to_owned)
        .collect()
}

impl Snapshot {
    pub fn collect(bin: &Path, last: &Snapshot) -> Snapshot {
        let mut snapshot = Snapshot::saved(&cli::config_home().join("uclip"));
        snapshot.installed = cli::service_unit().exists();
        if let Some(enabled) = enabled_units() {
            snapshot.starts_at_login = enabled.iter().any(|unit| unit == SERVICE);
            snapshot.updates_itself = enabled.iter().any(|unit| unit == UPGRADE_TIMER);
        } else {
            snapshot.starts_at_login = last.starts_at_login;
            snapshot.updates_itself = last.updates_itself;
        }
        let port = read_json::<Config>(&cli::config_home().join("uclip/config.json")).port();
        snapshot.daemon = cli::run(
            Path::new("timeout"),
            &[
                STATUS_TIMEOUT,
                &bin.to_string_lossy(),
                "status",
                "--json",
                "--port",
                &port.to_string(),
            ],
        )
        .ok()
        .and_then(|body| serde_json::from_str(&body).ok());
        snapshot
    }

    fn saved(dir: &Path) -> Snapshot {
        let config: Config = read_json(&dir.join("config.json"));
        let iphone = dir.join("iphone.udid").exists().then(|| Phone {
            wifi: read_json::<IPhoneSettings>(&dir.join("iphone.json")).wifi,
            enabled: config.iphone_enabled(),
        });
        let pairing: AndroidPairing = read_json(&dir.join("android.json"));
        let android = (!pairing.serial.is_empty()).then_some(Phone {
            wifi: !pairing.address.is_empty(),
            enabled: config.android_enabled,
        });
        Snapshot {
            iphone,
            android,
            ..Snapshot::default()
        }
    }

    pub fn is_set_up(&self) -> bool {
        self.installed || self.daemon.is_some()
    }

    pub fn peers(&self) -> &[Peer] {
        self.daemon
            .as_ref()
            .and_then(|daemon| daemon.sync_peers.as_deref())
            .unwrap_or_default()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn config_fallbacks_match_the_cli() {
        let config = |json| serde_json::from_str::<Config>(json).unwrap();
        assert_eq!(config(r#"{"port":0}"#).port(), DEFAULT_PORT);
        assert!(!config(r#"{"shortcuts_enabled":false}"#).iphone_enabled());
        assert!(config(r#"{"shortcuts_enabled":false,"iphone_enabled":true}"#).iphone_enabled());
    }
}
