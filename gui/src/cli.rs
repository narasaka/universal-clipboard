use std::env;
use std::ffi::OsString;
use std::fs;
use std::io::{BufRead, BufReader, Read};
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::mpsc::Sender;
use std::sync::{Arc, Mutex};
use std::thread;

use rune::Waker;

use crate::event::Event;

const BUILT_FROM_SOURCE: &str = "built from source";
pub const INSTALL_COMMAND: &str = "curl -fsSL https://www.aurumsquared.com/uclip/install.sh | sh";

#[derive(Clone, Debug, PartialEq)]
pub struct Build {
    pub version: String,
    pub packaged: bool,
}

pub fn config_home() -> PathBuf {
    env::var_os("XDG_CONFIG_HOME")
        .filter(|dir| !dir.is_empty())
        .map(PathBuf::from)
        .unwrap_or_else(|| home().join(".config"))
}

pub fn service_unit() -> PathBuf {
    config_home().join("systemd/user/uclip.service")
}

fn home() -> PathBuf {
    env::var_os("HOME").map(PathBuf::from).unwrap_or_default()
}

pub fn locate() -> Option<(PathBuf, Build)> {
    let unit = fs::read_to_string(service_unit()).unwrap_or_default();
    let beside_gui = env::current_exe()
        .ok()
        .and_then(|exe| Some(exe.parent()?.join("uclip")));
    let on_path = env::var_os("PATH").unwrap_or_default();
    candidates(&unit, beside_gui, &on_path, &home())
        .into_iter()
        .find_map(|bin| build(&bin).map(|build| (bin, build)))
}

fn candidates(
    unit: &str,
    beside_gui: Option<PathBuf>,
    path: &OsString,
    home: &Path,
) -> Vec<PathBuf> {
    let mut found = Vec::new();
    found.extend(service_binary(unit));
    found.extend(beside_gui);
    found.extend(env::split_paths(path).map(|dir| dir.join("uclip")));
    found.push(home.join(".local/bin/uclip"));
    found.push(home.join("go/bin/uclip"));
    found
}

fn service_binary(unit: &str) -> Option<PathBuf> {
    let quoted = unit
        .lines()
        .find_map(|line| line.strip_prefix("ExecStart=:"))?
        .strip_suffix(" up")?;
    let path: String = serde_json::from_str(quoted).ok()?;
    Some(PathBuf::from(path.replace("%%", "%")))
}

fn build(bin: &Path) -> Option<Build> {
    if !bin.is_file() {
        return None;
    }
    let out = run(bin, &["version"]).ok()?;
    let (version, platform) = out.strip_prefix("uclip ")?.split_once(' ')?;
    Some(Build {
        version: version.to_owned(),
        packaged: !platform.contains(BUILT_FROM_SOURCE),
    })
}

pub fn run(bin: &Path, args: &[&str]) -> Result<String, String> {
    finish(Command::new(bin).args(args).stdout(Stdio::piped()), args)
}

pub fn run_past_exit(bin: &Path, args: &[&str]) -> Result<String, String> {
    finish(
        Command::new(bin)
            .args(args)
            .stdout(Stdio::piped())
            .process_group(0),
        args,
    )
}

fn finish(command: &mut Command, args: &[&str]) -> Result<String, String> {
    let out = command
        .stdin(Stdio::null())
        .stderr(Stdio::piped())
        .spawn()
        .and_then(|child| child.wait_with_output())
        .map_err(|err| err.to_string())?;
    if out.status.success() {
        return Ok(String::from_utf8_lossy(&out.stdout).into_owned());
    }
    let stderr = String::from_utf8_lossy(&out.stderr);
    Err(error_message(&stderr).unwrap_or_else(|| format!("uclip {} failed", args.join(" "))))
}

pub fn error_message(stderr: &str) -> Option<String> {
    stderr
        .lines()
        .rev()
        .find_map(|line| line.strip_prefix("error: "))
        .map(str::to_owned)
}

pub struct Setup {
    child: Arc<Mutex<Child>>,
}

impl Setup {
    pub fn start(
        bin: &Path,
        args: &[&str],
        run: u64,
        events: Sender<Event>,
        wake: Waker,
    ) -> Result<Setup, String> {
        let mut command = Command::new(bin);
        command
            .args(args)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        unsafe { command.pre_exec(accept_interrupts) };
        let mut child = command.spawn().map_err(|err| err.to_string())?;
        let stdout = child.stdout.take().expect("stdout is piped");
        let stderr = child.stderr.take().expect("stderr is piped");
        let child = Arc::new(Mutex::new(child));
        let waited = child.clone();
        thread::spawn(move || {
            let progress = forward_lines(stdout, run, events.clone(), wake.clone());
            let diagnostics = forward_lines(stderr, run, events.clone(), wake.clone());
            let _ = progress.join();
            let log = diagnostics.join().unwrap_or_default();
            let ok = waited
                .lock()
                .expect("setup process lock")
                .wait()
                .is_ok_and(|status| status.success());
            let result = if ok {
                Ok(())
            } else {
                Err(error_message(&log).unwrap_or_else(|| "UClip setup stopped early".into()))
            };
            let _ = events.send(Event::SetupFinished { run, result });
            wake();
        });
        Ok(Setup { child })
    }

    fn interrupt(&self) {
        let Ok(mut child) = self.child.try_lock() else {
            return;
        };
        if matches!(child.try_wait(), Ok(None)) {
            unsafe { libc::kill(child.id() as libc::pid_t, libc::SIGINT) };
        }
    }
}

impl Drop for Setup {
    fn drop(&mut self) {
        self.interrupt();
    }
}

fn accept_interrupts() -> std::io::Result<()> {
    if unsafe { libc::signal(libc::SIGINT, libc::SIG_DFL) } == libc::SIG_ERR {
        return Err(std::io::Error::last_os_error());
    }
    Ok(())
}

fn forward_lines(
    source: impl Read + Send + 'static,
    run: u64,
    events: Sender<Event>,
    wake: Waker,
) -> thread::JoinHandle<String> {
    thread::spawn(move || {
        let mut log = String::new();
        for line in BufReader::new(source).lines().map_while(Result::ok) {
            log.push_str(&line);
            log.push('\n');
            let _ = events.send(Event::SetupLine { run, line });
            wake();
        }
        log
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_running_service_wins_over_a_stale_binary_on_path() {
        let unit =
            "[Service]\nType=notify\nExecStart=:\"/opt/50%% off/uclip\" up\nRestart=always\n";
        let found = candidates(
            unit,
            Some("/build/uclip".into()),
            &"/shims:/usr/bin".into(),
            Path::new("/home/me"),
        );
        assert_eq!(found[0], Path::new("/opt/50% off/uclip"));
        assert_eq!(found[1], Path::new("/build/uclip"));
        assert_eq!(found[2], Path::new("/shims/uclip"));
    }

    #[test]
    fn source_builds_are_still_marked_by_the_cli() {
        assert!(include_str!("../../cmd/uclip/main.go").contains(BUILT_FROM_SOURCE));
    }

    #[test]
    fn a_version_manager_shim_that_only_fails_is_not_usable() {
        assert_eq!(build(Path::new("/bin/false")), None);
        assert_eq!(build(Path::new("/bin/true")), None);
    }

    #[test]
    fn cancelling_stops_setup_even_when_the_launcher_ignored_interrupts() {
        unsafe { libc::signal(libc::SIGINT, libc::SIG_IGN) };
        let (events, finished) = std::sync::mpsc::channel();
        let setup =
            Setup::start(Path::new("/bin/sleep"), &["5"], 1, events, Arc::new(|| {})).unwrap();
        drop(setup);
        assert!(
            finished
                .recv_timeout(std::time::Duration::from_secs(3))
                .is_ok()
        );
    }
}
