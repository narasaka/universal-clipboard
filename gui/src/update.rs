use std::env;
use std::fs;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Command;

use crate::cli;

pub const VERSION: Option<&str> = option_env!("UCLIP_VERSION");
const AVAILABLE: &str = " is available";
const UP_TO_DATE: &str = " is up to date";
const OFFLINE: [&str; 3] = ["dial tcp", "i/o timeout", "deadline exceeded"];

pub fn installed() -> Option<PathBuf> {
    replacement(&fs::read_link("/proc/self/exe").ok()?)
}

fn replacement(running: &Path) -> Option<PathBuf> {
    let path = PathBuf::from(running.to_str()?.strip_suffix(" (deleted)")?);
    path.is_file().then_some(path)
}

pub fn restart() -> Result<(), String> {
    let Some(app) = installed() else {
        return Err("The new version is missing. Run the UClip installer again".into());
    };
    let error = Command::new(app).args(env::args_os().skip(1)).exec();
    Err(format!(
        "Could not restart UClip: {error}. Close it and open it again"
    ))
}

pub fn check(bin: &Path) -> Result<Option<String>, String> {
    cli::run(bin, &["upgrade", "--check"])
        .and_then(|out| newer_version(&out))
        .map_err(plain)
}

pub fn install(bin: &Path) -> Result<(), String> {
    cli::run_past_exit(bin, &["upgrade"])
        .map(|_| ())
        .map_err(plain)
}

fn newer_version(output: &str) -> Result<Option<String>, String> {
    let answer = output.lines().find_map(|line| line.strip_prefix("UClip "));
    if let Some((version, _)) = answer.and_then(|answer| answer.split_once(AVAILABLE)) {
        return Ok(Some(version.to_owned()));
    }
    match answer {
        Some(answer) if answer.contains(UP_TO_DATE) => Ok(None),
        _ => Err("Could not check for updates. Try again later".into()),
    }
}

fn plain(error: String) -> String {
    if OFFLINE.iter().any(|sign| error.contains(sign)) {
        "Could not reach UClip's download server. Check your internet connection and try again"
            .into()
    } else {
        error
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_a_replaced_app_asks_for_a_restart() {
        let app = env::current_exe().unwrap();
        let deleted = |path: &Path| PathBuf::from(format!("{} (deleted)", path.display()));
        assert_eq!(replacement(&deleted(&app)), Some(app.clone()));
        assert_eq!(replacement(&app), None);
        assert_eq!(replacement(&deleted(Path::new("/gone/uclip-gui"))), None);
    }

    #[test]
    fn the_answer_to_an_update_check_is_understood() {
        let source = include_str!("../../cmd/uclip/upgrade.go");
        let printed = |marker: &str| {
            let start = source.find(marker).expect("the CLI prints this answer");
            let line = source[..start].rfind('"').unwrap() + 1;
            source[line..]
                .split("\\n")
                .next()
                .unwrap()
                .replace("%s", "v1.2.3")
        };
        assert_eq!(
            newer_version(&printed(AVAILABLE)),
            Ok(Some("v1.2.3".into()))
        );
        assert_eq!(newer_version(&printed(UP_TO_DATE)), Ok(None));
        assert!(newer_version("").is_err());
    }
}
