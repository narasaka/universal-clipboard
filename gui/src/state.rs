use crate::backend::Backend;
use crate::event::Event;
use crate::pairing::{self, Device, Distro, Failure, Link, Stage};
use crate::snapshot::Snapshot;

const LOGO_ONLY: f64 = 0.05;
const LOGO_DRAWN: f64 = 0.95;
const COPIED_NOTE: f64 = 1.8;
pub const GREETING: &str = "Hello from UClip";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Screen {
    Launch,
    Logo,
    MissingCli,
    Welcome,
    Devices,
    Connection,
    Guide(usize),
    Pairing,
    Done,
    Home,
}

pub const ANDROID_GUIDES: usize = 2;

pub struct State {
    pub screen: Screen,
    pub adding_device: bool,
    pub device: Device,
    pub link: Link,
    pub stage: Stage,
    pub failure: Option<Failure>,
    pub run: u64,
    pub running: bool,
    pub snapshot: Snapshot,
    pub baseline_sync: String,
    pub greeted: bool,
    pub arrived: bool,
    pub notice: Option<String>,
    pub updated: bool,
    pub copied_until: f64,
    pub now: f64,
    pub backend: Backend,
    cli_found: Option<bool>,
    distro: Distro,
}

impl State {
    pub fn new(backend: Backend) -> State {
        State {
            screen: Screen::Launch,
            adding_device: false,
            device: Device::IPhone,
            link: Link::Wifi,
            stage: Stage::Plug,
            failure: None,
            run: 0,
            running: false,
            snapshot: Snapshot::default(),
            baseline_sync: String::new(),
            greeted: false,
            arrived: false,
            notice: None,
            updated: false,
            copied_until: 0.0,
            now: 0.0,
            backend,
            cli_found: None,
            distro: Distro::detect(),
        }
    }

    pub fn tick(&mut self, now: f64) -> bool {
        let copied = self.copied();
        self.now = now;
        let mut changed = copied != self.copied();
        while let Some(event) = self.backend.next_event(now) {
            self.apply(event);
            changed = true;
        }
        let before = self.screen;
        match self.screen {
            Screen::Launch | Screen::Logo if self.snapshot.is_set_up() => self.leave_logo(),
            Screen::Launch if now >= LOGO_ONLY => self.screen = Screen::Logo,
            Screen::Logo if now >= LOGO_DRAWN => self.leave_logo(),
            Screen::MissingCli => self.leave_logo(),
            _ => {}
        }
        changed || before != self.screen
    }

    pub fn next_wake(&self) -> Option<f64> {
        let logo = match self.screen {
            Screen::Launch => Some(LOGO_ONLY),
            Screen::Logo if self.now < LOGO_DRAWN => Some(LOGO_DRAWN),
            _ => None,
        };
        let copied = self.copied().then_some(self.copied_until);
        [logo, copied, self.backend.next_due()]
            .into_iter()
            .flatten()
            .min_by(f64::total_cmp)
    }

    fn leave_logo(&mut self) {
        match self.cli_found {
            None => {}
            Some(false) => self.screen = Screen::MissingCli,
            Some(true) if self.snapshot.is_set_up() => self.screen = Screen::Home,
            Some(true) => self.screen = Screen::Welcome,
        }
    }

    fn apply(&mut self, event: Event) {
        match event {
            Event::CliChecked { found } => self.cli_found = Some(found),
            Event::Snapshot(snapshot) => self.observe(snapshot),
            Event::SetupLine { run, line } if run == self.run && self.stage != Stage::Start => {
                if let Some(stage) = pairing::stage_for_line(&line) {
                    self.stage = stage;
                }
            }
            Event::SetupFinished { run, result } if run == self.run => self.finish_setup(result),
            Event::SetupLine { .. } | Event::SetupFinished { .. } => {}
            Event::Copied => self.greeted = true,
            Event::Updated => self.updated = true,
            Event::ActionFailed(error) => {
                self.notice = Some(pairing::explain(&error, self.distro).message);
            }
        }
    }

    fn observe(&mut self, snapshot: Snapshot) {
        if let Some(daemon) = &snapshot.daemon {
            let stats = &daemon.stats;
            if self.screen == Screen::Done
                && self.device.origin() == Some(&stats.last_origin)
                && stats.last_sync_at != self.baseline_sync
            {
                self.arrived = true;
            }
        }
        self.snapshot = snapshot;
    }

    fn finish_setup(&mut self, result: Result<(), String>) {
        self.running = false;
        match result {
            Ok(()) => {
                self.baseline_sync = self.last_sync();
                self.greeted = false;
                self.arrived = false;
                self.go(Screen::Done);
                if self.paused(self.device) {
                    self.set_phone(self.device, true);
                }
                self.backend.expect_copy_from(self.device, self.now);
            }
            Err(error) if pairing::needs_developer_mode(&error) => {
                self.stage = Stage::DeveloperMode;
            }
            Err(error) => self.failure = Some(pairing::explain(&error, self.distro)),
        }
    }

    fn last_sync(&self) -> String {
        self.snapshot
            .daemon
            .as_ref()
            .map(|daemon| daemon.stats.last_sync_at.clone())
            .unwrap_or_default()
    }

    pub fn go(&mut self, screen: Screen) {
        self.screen = screen;
        self.notice = None;
    }

    pub fn add_device(&mut self) {
        self.adding_device = true;
        self.go(Screen::Devices);
    }

    pub fn next(&mut self) {
        match self.screen {
            Screen::Welcome => self.go(Screen::Devices),
            Screen::Devices if self.device == Device::Computer => self.go(Screen::Guide(0)),
            Screen::Devices => self.go(Screen::Connection),
            Screen::Connection if self.device == Device::Android => self.go(Screen::Guide(0)),
            Screen::Connection => self.begin_setup(),
            Screen::Guide(page) if page + 1 < self.guides() => self.go(Screen::Guide(page + 1)),
            Screen::Guide(_) => self.begin_setup(),
            Screen::Done => self.go(Screen::Home),
            _ => {}
        }
    }

    pub fn back(&mut self) {
        match self.screen {
            Screen::Devices if self.snapshot.is_set_up() => self.go(Screen::Home),
            Screen::Devices => self.go(Screen::Welcome),
            Screen::Connection => self.go(Screen::Devices),
            Screen::Guide(0) if self.device == Device::Computer => self.go(Screen::Devices),
            Screen::Guide(0) => self.go(Screen::Connection),
            Screen::Guide(page) => self.go(Screen::Guide(page - 1)),
            Screen::Pairing => {
                self.cancel_setup();
                match self.guides() {
                    0 => self.go(Screen::Connection),
                    pages => self.go(Screen::Guide(pages - 1)),
                }
            }
            _ => {}
        }
    }

    pub fn can_go_back(&self) -> bool {
        match self.screen {
            Screen::Devices | Screen::Connection | Screen::Guide(_) => true,
            Screen::Pairing => !(self.running && self.stage == Stage::Start),
            _ => false,
        }
    }

    pub fn guides(&self) -> usize {
        match self.device {
            Device::IPhone => 0,
            Device::Android => ANDROID_GUIDES,
            Device::Computer => 1,
        }
    }

    pub fn begin_setup(&mut self) {
        self.run += 1;
        self.running = true;
        self.failure = None;
        self.stage = self.device.first_stage();
        self.go(Screen::Pairing);
        self.backend
            .start_setup(self.device, self.link, self.run, self.now);
    }

    pub fn cancel_setup(&mut self) {
        self.run += 1;
        self.running = false;
        self.failure = None;
        self.backend.cancel_setup();
    }

    fn paused(&self, device: Device) -> bool {
        let phone = match device {
            Device::IPhone => &self.snapshot.iphone,
            Device::Android => &self.snapshot.android,
            Device::Computer => &None,
        };
        phone.as_ref().is_some_and(|phone| !phone.enabled)
    }

    pub fn send_greeting(&mut self) {
        self.notice = None;
        self.backend.run(&["copy", GREETING], self.now);
    }

    pub fn set_sync(&mut self, on: bool) {
        self.notice = None;
        self.backend
            .run(&[if on { "start" } else { "stop" }], self.now);
    }

    pub fn set_phone(&mut self, device: Device, on: bool) {
        self.notice = None;
        let (phone, flag) = match device {
            Device::IPhone => (&mut self.snapshot.iphone, "--iphone"),
            Device::Android => (&mut self.snapshot.android, "--android"),
            Device::Computer => return,
        };
        if let Some(phone) = phone {
            phone.enabled = on;
        }
        self.backend
            .run(&[if on { "start" } else { "stop" }, flag], self.now);
    }

    pub fn restart(&mut self) {
        self.updated = false;
        if let Err(error) = self.backend.restart() {
            self.updated = true;
            self.notice = Some(error);
        }
    }

    pub fn note_copied(&mut self) {
        self.copied_until = self.now + COPIED_NOTE;
    }

    pub fn copied(&self) -> bool {
        self.now < self.copied_until
    }

    pub fn connected(&self, device: Device) -> Option<bool> {
        let phones = self.snapshot.daemon.as_ref()?.phones?;
        match device {
            Device::IPhone => Some(phones.iphone),
            Device::Android => Some(phones.android),
            Device::Computer => None,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::demo::Demo;

    fn wait_for(state: &mut State, screen: Screen) {
        let deadline = state.now + 30.0;
        while state.screen != screen {
            state.tick(state.now + 0.1);
            assert!(
                state.now < deadline,
                "stuck on {:?} waiting for {screen:?}",
                state.screen
            );
        }
    }

    #[test]
    fn iphone_setup_resumes_after_turning_on_developer_mode() {
        let mut state = State::new(Backend::Demo(Demo::new()));
        wait_for(&mut state, Screen::Welcome);
        state.next();
        state.next();
        state.next();
        while state.running {
            state.tick(state.now + 0.1);
        }
        assert_eq!(
            (state.stage, state.failure.is_none()),
            (Stage::DeveloperMode, true)
        );
        state.begin_setup();
        wait_for(&mut state, Screen::Done);
        assert!(!state.arrived);
        while !state.arrived {
            state.tick(state.now + 0.1);
            assert!(state.now < 60.0);
        }
    }

    #[test]
    fn cancelling_the_demo_leaves_nothing_set_up() {
        let mut state = State::new(Backend::Demo(Demo::new()));
        state.device = Device::Android;
        state.begin_setup();
        state.back();
        while state.now < 20.0 {
            state.tick(state.now + 0.1);
        }
        assert_eq!(state.snapshot, Snapshot::default());
    }

    #[test]
    fn setting_up_a_paused_phone_again_resumes_it() {
        let mut state = State::new(Backend::Idle);
        state.snapshot.iphone = Some(crate::snapshot::Phone {
            wifi: true,
            enabled: false,
        });
        state.finish_setup(Ok(()));
        assert!(state.snapshot.iphone.unwrap().enabled);
    }

    #[test]
    fn a_cancelled_run_cannot_advance_the_next_one() {
        let mut state = State::new(Backend::Demo(Demo::new()));
        state.begin_setup();
        let cancelled = state.run;
        state.back();
        state.apply(Event::SetupFinished {
            run: cancelled,
            result: Ok(()),
        });
        assert_eq!(state.screen, Screen::Connection);
        state.begin_setup();
        state.apply(Event::SetupLine {
            run: cancelled,
            line: "Paired iPhone.".into(),
        });
        assert_eq!(state.stage, Stage::Plug);
    }

    #[test]
    fn a_late_trust_line_does_not_undo_a_finished_pairing() {
        let mut state = State::new(Backend::Idle);
        state.begin_setup();
        for line in ["Paired iPhone.", "Tap Trust on the iPhone if prompted."] {
            state.apply(Event::SetupLine {
                run: state.run,
                line: line.into(),
            });
        }
        assert_eq!(state.stage, Stage::Start);
    }

    #[test]
    fn turning_sync_off_in_the_demo_keeps_it_off() {
        let mut state = State::new(Backend::Demo(Demo::new()));
        state.device = Device::Android;
        state.begin_setup();
        wait_for(&mut state, Screen::Done);
        state.next();
        state.set_sync(false);
        let stopped = state.now;
        while state.now < stopped + 10.0 {
            state.tick(state.now + 0.1);
        }
        assert!(state.snapshot.daemon.is_none());
    }

    #[test]
    fn an_old_phone_copy_does_not_count_as_the_first_sync() {
        let mut state = State::new(Backend::Idle);
        let mut snapshot = Snapshot::default();
        let daemon = snapshot.daemon.insert(Default::default());
        daemon.device = "desk".into();
        daemon.stats.last_origin = "iPhone (CoreDevice)".into();
        daemon.stats.last_sync_at = "yesterday".into();
        state.observe(snapshot.clone());
        state.finish_setup(Ok(()));
        state.observe(snapshot.clone());
        assert!(!state.arrived);
        snapshot.daemon.as_mut().unwrap().stats.last_sync_at = "now".into();
        state.observe(snapshot);
        assert!(state.arrived);
    }
}
