use std::path::{Path, PathBuf};
use std::sync::mpsc::{Receiver, RecvTimeoutError, Sender, channel};
use std::thread;
use std::time::{Duration, Instant};

use rune::Waker;

use crate::cli::{self, Build, Setup};
use crate::demo::Demo;
use crate::event::Event;
use crate::pairing::{Device, Link};
use crate::snapshot::Snapshot;
use crate::update;

const STATUS_INTERVAL: Duration = Duration::from_millis(1500);
const FINISHING_LIMIT: Duration = Duration::from_secs(8);
const RUNNING_IN_TERMINAL: &str =
    "UClip is still running in a terminal. Press Ctrl+C there to stop it";
const MISSING_CLI_INTERVAL: Duration = Duration::from_secs(3);

pub enum Backend {
    Idle,
    Live(Live),
    Demo(Demo),
}

impl Backend {
    pub fn start_setup(&mut self, device: Device, link: Link, run: u64, now: f64) {
        match self {
            Backend::Idle => {}
            Backend::Live(live) => live.start_setup(device, link, run),
            Backend::Demo(demo) => demo.start_setup(device, link, run, now),
        }
    }

    pub fn cancel_setup(&mut self) {
        match self {
            Backend::Idle => {}
            Backend::Live(live) => live.setup = None,
            Backend::Demo(demo) => demo.cancel_setup(),
        }
    }

    pub fn run(&mut self, args: &[&str], now: f64) {
        match self {
            Backend::Idle => {}
            Backend::Live(live) => live.run(args),
            Backend::Demo(demo) => demo.run(args, now),
        }
    }

    pub fn finish(&mut self) {
        if let Backend::Live(live) = self {
            live.finish_requests();
        }
    }

    pub fn check_for_update(&mut self, now: f64) {
        match self {
            Backend::Idle => {}
            Backend::Live(live) => {
                live.in_background(|bin| vec![Event::UpdateChecked(update::check(bin))]);
            }
            Backend::Demo(demo) => demo.check_for_update(now),
        }
    }

    pub fn install_update(&mut self, now: f64) {
        match self {
            Backend::Idle => {}
            Backend::Live(live) => live.in_background(|bin| {
                let result = update::install(bin);
                let replaced = update::installed().map(|_| Event::Updated);
                replaced
                    .into_iter()
                    .chain([Event::UpdateFinished(result)])
                    .collect()
            }),
            Backend::Demo(demo) => demo.install_update(now),
        }
    }

    pub fn expect_copy_from(&mut self, device: Device, now: f64) {
        if let Backend::Demo(demo) = self {
            demo.expect_copy_from(device, now);
        }
    }

    pub fn restart(&mut self) -> Result<(), String> {
        match self {
            Backend::Live(live) => {
                live.finish_requests();
                update::restart()
            }
            _ => Ok(()),
        }
    }

    pub fn next_event(&mut self, now: f64) -> Option<Event> {
        match self {
            Backend::Idle => None,
            Backend::Live(live) => live.next_event(),
            Backend::Demo(demo) => demo.next_event(now),
        }
    }

    pub fn next_due(&self) -> Option<f64> {
        match self {
            Backend::Demo(demo) => demo.next_due(),
            _ => None,
        }
    }
}

enum Request {
    Run(Vec<String>),
}

enum Report {
    Ready(PathBuf, Build),
    Ran,
    Event(Event),
}

pub struct Live {
    bin: Option<PathBuf>,
    setup: Option<Setup>,
    reports: Receiver<Report>,
    requests: Sender<Request>,
    pending: usize,
    events: Receiver<Event>,
    sender: Sender<Event>,
    wake: Waker,
}

impl Live {
    pub fn start(wake: Waker) -> Live {
        let (report, reports) = channel();
        let (requests, inbox) = channel();
        let (sender, events) = channel();
        let worker_wake = wake.clone();
        thread::spawn(move || worker(report, inbox, worker_wake));
        Live {
            bin: None,
            setup: None,
            reports,
            requests,
            pending: 0,
            events,
            sender,
            wake,
        }
    }

    fn start_setup(&mut self, device: Device, link: Link, run: u64) {
        self.setup = None;
        let Some(bin) = &self.bin else { return };
        let args = device.setup_args(link);
        let started = Setup::start(bin, &args, run, self.sender.clone(), self.wake.clone());
        match started {
            Ok(setup) => self.setup = Some(setup),
            Err(error) => {
                let _ = self.sender.send(Event::SetupFinished {
                    run,
                    result: Err(error),
                });
            }
        }
    }

    fn finish_requests(&mut self) {
        let deadline = Instant::now() + FINISHING_LIMIT;
        while self.pending > 0 {
            let left = deadline.saturating_duration_since(Instant::now());
            match self.reports.recv_timeout(left) {
                Ok(Report::Ran) => self.pending -= 1,
                Ok(Report::Event(event)) => {
                    let _ = self.sender.send(event);
                }
                Ok(Report::Ready(..)) => {}
                Err(_) => return,
            }
        }
    }

    fn in_background(&self, work: impl FnOnce(&Path) -> Vec<Event> + Send + 'static) {
        let Some(bin) = self.bin.clone() else { return };
        let (sender, wake) = (self.sender.clone(), self.wake.clone());
        thread::spawn(move || {
            for event in work(&bin) {
                let _ = sender.send(event);
            }
            wake();
        });
    }

    fn run(&mut self, args: &[&str]) {
        let args = args.iter().map(|arg| arg.to_string()).collect();
        if self.requests.send(Request::Run(args)).is_ok() {
            self.pending += 1;
        }
    }

    fn next_event(&mut self) -> Option<Event> {
        if let Ok(event) = self.events.try_recv() {
            return Some(event);
        }
        match self.reports.try_recv().ok()? {
            Report::Ready(bin, build) => {
                self.bin = Some(bin);
                Some(Event::CliChecked(Some(build)))
            }
            Report::Event(event) => Some(event),
            Report::Ran => {
                self.pending -= 1;
                self.next_event()
            }
        }
    }
}

fn worker(report: Sender<Report>, requests: Receiver<Request>, wake: Waker) {
    let send = |message| {
        let alive = report.send(message).is_ok();
        wake();
        alive
    };
    let (bin, build) = loop {
        if let Some(found) = cli::locate() {
            break found;
        }
        if !send(Report::Event(Event::CliChecked(None))) {
            return;
        }
        thread::sleep(MISSING_CLI_INTERVAL);
    };
    let mut last = Snapshot::collect(&bin, &Snapshot::default());
    if !send(Report::Event(Event::Snapshot(last.clone())))
        || !send(Report::Ready(bin.clone(), build))
    {
        return;
    }
    let mut updated = false;
    loop {
        if !updated && update::installed().is_some() {
            updated = true;
            if !send(Report::Event(Event::Updated)) {
                return;
            }
        }
        let mut next = requests.recv_timeout(STATUS_INTERVAL);
        let acted = next.is_ok();
        while let Ok(Request::Run(args)) = next {
            let args: Vec<&str> = args.iter().map(String::as_str).collect();
            let mut result = cli::run(&bin, &args).map(|_| ());
            if !send(Report::Ran) {
                return;
            }
            if result.is_ok() && args == ["stop"] && Snapshot::collect(&bin, &last).daemon.is_some()
            {
                result = Err(RUNNING_IN_TERMINAL.into());
            }
            let outcome = match result {
                Err(error) => Some(Event::ActionFailed(error)),
                Ok(()) if args[0] == "copy" => Some(Event::Copied),
                Ok(()) => None,
            };
            if let Some(event) = outcome
                && !send(Report::Event(event))
            {
                return;
            }
            next = requests.recv_timeout(Duration::ZERO);
        }
        if next.is_err_and(|error| error == RecvTimeoutError::Disconnected) {
            return;
        }
        let snapshot = Snapshot::collect(&bin, &last);
        if (acted || snapshot != last) && !send(Report::Event(Event::Snapshot(snapshot.clone()))) {
            return;
        }
        last = snapshot;
    }
}
