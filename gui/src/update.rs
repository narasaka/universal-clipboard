use std::env;
use std::fs;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Command;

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
}
