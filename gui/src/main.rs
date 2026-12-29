mod backend;
mod cli;
mod demo;
mod event;
mod motion;
mod pairing;
mod phone;
mod scene;
mod screens;
mod snapshot;
mod state;
mod theme;
mod ui;
mod update;

use std::env;

use rune::{App, AppSpec, Cx, El, Key, KeyEvent, Spring, Transition, Tx, Waker, el};

use backend::{Backend, Live};
use demo::Demo;
use pairing::{Device, Link, Stage};
use state::{Screen, State};
use theme::{Palette, TRAVEL};

const APP_ID: &str = "uclip-gui";
const DEMO_FLAG: &str = "--demo";
const LOGO: f32 = 60.0;
const LOGO_SMALL: f32 = 30.0;

fn view(s: &State, cx: &mut Cx<State>) -> El {
    let p = Palette::new(cx.system_dark());
    let (w, h) = cx.window_size();
    let started = !matches!(s.screen, Screen::Launch | Screen::Logo);
    let mut root = el().w_full().h_full().fill(p.paper);
    if started {
        root = root.child(screens::screen(s, &p, w, h));
    }
    if s.screen != Screen::Launch {
        let small = LOGO_SMALL / LOGO;
        let (scale, x, y) = match s.screen {
            Screen::Logo => (1.0, w / 2.0, h / 2.0),
            Screen::Home | Screen::Settings => {
                let (left, _) = screens::home_column(w);
                (small, left + LOGO_SMALL / 2.0, screens::HEADER / 2.0)
            }
            _ => (small, w / 2.0, screens::HEADER / 2.0),
        };
        root = root.child(
            ui::logo(LOGO)
                .key("logo")
                .absolute(x - LOGO / 2.0, y - LOGO / 2.0)
                .scale(scale)
                .motion(TRAVEL)
                .transition(Transition::opacity())
                .transition_motion(Spring::new(0.4, 0.0), Spring::new(0.2, 0.0)),
        );
    }
    root
}

fn poll(s: &mut State, now: f64, tx: &mut Tx) -> bool {
    let changed = s.tick(now);
    if changed {
        tx.animated();
    }
    if let Some(due) = s.next_wake() {
        tx.wake_at(due);
    }
    changed
}

fn on_key(s: &mut State, event: &KeyEvent, _: &mut Tx) -> bool {
    if event.key == Key::Escape && s.can_go_back() {
        s.back();
        return true;
    }
    false
}

fn go_live(s: &mut State, wake: Waker) {
    if matches!(s.backend, Backend::Idle) {
        s.backend = Backend::Live(Live::start(wake));
    }
}

fn onboarding(s: &mut State, device: Device, screen: Screen) {
    *s = State::new(Backend::Demo(Demo::new()));
    s.device = device;
    s.go(screen);
}

fn pairing_at(s: &mut State, device: Device, stage: Stage) {
    onboarding(s, device, Screen::Pairing);
    s.stage = stage;
    s.running = stage != Stage::DeveloperMode;
}

type Scene = (&'static str, fn(&mut State));

const SCENES: &[Scene] = &[
    ("intro", |s| *s = State::new(Backend::Demo(Demo::new()))),
    ("paired", |s| {
        *s = State::new(Backend::Demo(Demo::already_paired()))
    }),
    ("sync-paused", |s| {
        *s = State::new(Backend::Demo(Demo::already_paired()));
        s.set_sync(false);
    }),
    ("updated", |s| {
        *s = State::new(Backend::Demo(Demo::updated()))
    }),
    ("settings", |s| {
        *s = State::new(Backend::Demo(Demo::already_paired()));
        s.go(Screen::Settings);
    }),
    ("settings-before-setup", |s| {
        onboarding(s, Device::IPhone, Screen::Settings)
    }),
    ("settings-checking", |s| {
        *s = State::new(Backend::Demo(Demo::already_paired()));
        s.go(Screen::Settings);
        s.check_for_update();
    }),
    ("settings-updated", |s| {
        *s = State::new(Backend::Demo(Demo::updated()));
        s.go(Screen::Settings);
    }),
    ("missing-cli", |s| {
        *s = State::new(Backend::Demo(Demo::without_cli()))
    }),
    ("welcome", |s| {
        onboarding(s, Device::IPhone, Screen::Welcome)
    }),
    ("devices", |s| {
        onboarding(s, Device::Android, Screen::Devices)
    }),
    ("devices-computer", |s| {
        onboarding(s, Device::Computer, Screen::Devices)
    }),
    ("connection", |s| {
        onboarding(s, Device::IPhone, Screen::Connection)
    }),
    ("connection-usb", |s| {
        onboarding(s, Device::Android, Screen::Connection);
        s.link = Link::Usb;
    }),
    ("guide-build-number", |s| {
        onboarding(s, Device::Android, Screen::Guide(0))
    }),
    ("guide-debugging", |s| {
        onboarding(s, Device::Android, Screen::Guide(1))
    }),
    ("guide-computer", |s| {
        onboarding(s, Device::Computer, Screen::Guide(0))
    }),
    ("plug", |s| pairing_at(s, Device::IPhone, Stage::Plug)),
    ("trust", |s| pairing_at(s, Device::IPhone, Stage::Trust)),
    ("unlock", |s| pairing_at(s, Device::IPhone, Stage::Unlock)),
    ("allow", |s| {
        pairing_at(s, Device::Android, Stage::AllowDebugging)
    }),
    ("developer-mode", |s| {
        pairing_at(s, Device::IPhone, Stage::DeveloperMode)
    }),
    ("starting", |s| pairing_at(s, Device::IPhone, Stage::Start)),
    ("failed", |s| {
        pairing_at(s, Device::IPhone, Stage::Plug);
        s.running = false;
        s.failure = Some(pairing::explain(
            "no iPhone detected. Check the USB data cable and usbmuxd, then try again",
            pairing::Distro::Arch,
        ));
    }),
    ("done", |s| onboarding(s, Device::IPhone, Screen::Done)),
];

fn main() {
    if env::args().nth(1).is_some_and(|arg| arg == "--version") {
        println!(
            "uclip-gui {}",
            update::VERSION.unwrap_or("(built from source)")
        );
        return;
    }
    let (demo, args): (Vec<String>, Vec<String>) =
        env::args().skip(1).partition(|arg| arg == DEMO_FLAG);
    let demo = !demo.is_empty();
    let spec = AppSpec::<State> {
        min_size: Some((420.0, 560.0)),
        scenes: SCENES,
        setup: Some(go_live),
        poll: Some(poll),
        on_key: Some(on_key),
        ..AppSpec::without_init("UClip", (720.0, 680.0), view)
    };
    App::new_with(spec, move || {
        State::new(if demo {
            Backend::Demo(Demo::new())
        } else {
            Backend::Idle
        })
    })
    .app_id(APP_ID)
    .args(args)
    .on_close(|s, _| s.close())
    .run();
}
