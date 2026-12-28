use std::fs;
use std::path::Path;

use serde::Deserialize;

use crate::cli;

const DEFAULT_PORT: u16 = 8377;

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Snapshot {
    pub installed: bool,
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
    iphone_enabled: bool,
    android_enabled: bool,
}

impl Default for Config {
    fn default() -> Self {
        Config {
            port: DEFAULT_PORT,
            iphone_enabled: true,
            android_enabled: true,
        }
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

impl Snapshot {
    pub fn collect(bin: &Path) -> Snapshot {
        let mut snapshot = Snapshot::saved(&cli::config_home().join("uclip"));
        snapshot.installed = cli::service_unit().exists();
        let port = read_json::<Config>(&cli::config_home().join("uclip/config.json")).port;
        snapshot.daemon = cli::run(bin, &["status", "--json", "--port", &port.to_string()])
            .ok()
            .and_then(|body| serde_json::from_str(&body).ok());
        snapshot
    }

    fn saved(dir: &Path) -> Snapshot {
        let config: Config = read_json(&dir.join("config.json"));
        let iphone = dir.join("iphone.udid").exists().then(|| Phone {
            wifi: read_json::<IPhoneSettings>(&dir.join("iphone.json")).wifi,
            enabled: config.iphone_enabled,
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
