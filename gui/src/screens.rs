use rune::{Align, El, LiveRegion, ScrollSpec, Transition, col, el, row, text};

use crate::cli::INSTALL_COMMAND;
use crate::pairing::{Device, Failure, Link, Stage};
use crate::scene;
use crate::snapshot::Phone;
use crate::state::{GREETING, Screen, State, Update};
use crate::theme::{BODY, Palette, SMALL, STRONG, TITLE};
use crate::ui::{self, Glyph, body, headline, note, rise, small};

pub const HEADER: f32 = 76.0;
const FOOTER: f32 = 104.0;
const HOME_COLUMN: f32 = 600.0;
const PAGE: f32 = 540.0;
const COLUMN: f32 = 420.0;
const GUTTER: f32 = 24.0;
const ONBOARDING_STEPS: usize = 5;

fn progress_index(s: &State) -> Option<usize> {
    if s.adding_device {
        return None;
    }
    match s.screen {
        Screen::Welcome => Some(0),
        Screen::Devices => Some(1),
        Screen::Connection => Some(2),
        Screen::Guide(_) | Screen::Pairing => Some(3),
        Screen::Done => Some(4),
        _ => None,
    }
}

pub fn home_column(width: f32) -> (f32, f32) {
    let column = HOME_COLUMN.min(width - 2.0 * GUTTER);
    ((width - column) / 2.0, column)
}

pub fn screen(s: &State, p: &Palette, width: f32, height: f32) -> El {
    if matches!(s.screen, Screen::Home | Screen::Settings) {
        app(s, p, width, height)
    } else {
        onboarding(s, p, width, height)
    }
}

fn onboarding(s: &State, p: &Palette, width: f32, height: f32) -> El {
    let room = (height - HEADER - FOOTER).max(0.0);
    let available = room.min(PAGE);
    let top = HEADER + (room - available) / 2.0;
    let column = COLUMN.min(width - 2.0 * GUTTER);
    let page = col()
        .key(format!("{:?}", s.screen))
        .w(column)
        .min_h(available)
        .justify_center()
        .items_center()
        .gap(24.0)
        .py(8.0)
        .transition(Transition::asymmetric(
            Transition::identity(),
            Transition::opacity(),
        ))
        .children(
            scene::scene(s, p)
                .map(|art| row().key("art").w_full().justify_center().child(art))
                .into_iter()
                .chain(content(s, p))
                .enumerate()
                .map(|(index, block)| rise(block, index)),
        );
    let back = s.can_go_back().then(|| {
        let label = if s.running { "Cancel" } else { "Back" };
        ui::quiet(p, "back", label)
            .absolute(12.0, (HEADER - 42.0) / 2.0)
            .on_press(State::back)
    });
    let settings = (s.screen == Screen::Welcome).then(|| {
        let (left, column) = home_column(width);
        ui::gear(p, false)
            .absolute(left + column - 34.0, (HEADER - 34.0) / 2.0)
            .on_press(State::toggle_settings)
    });
    el().size(width, height)
        .child(
            col()
                .key("page")
                .absolute(0.0, top)
                .size(width, available)
                .items_center()
                .scroll(ScrollSpec::default())
                .scroll_edge_fade(20.0)
                .child(page),
        )
        .child(
            footer(s, p)
                .absolute(0.0, top + available)
                .size(width, FOOTER),
        )
        .children(back)
        .children(settings)
}

fn footer(s: &State, p: &Palette) -> El {
    let action = match primary_action(s) {
        Some((key, label)) => {
            let button = if key == "skip" {
                ui::quiet(p, key, label)
            } else {
                ui::primary(p, key, label)
            };
            Some(button.transition(Transition::opacity()).on_press(advance))
        }
        None if s.running => Some(waiting(p, waiting_for(s.stage))),
        None => None,
    };
    col()
        .items_center()
        .gap(22.0)
        .child(row().h(42.0).items_center().children(action))
        .children(progress_index(s).map(|step| ui::progress(p, step, ONBOARDING_STEPS)))
}

fn waiting(p: &Palette, reason: &str) -> El {
    row()
        .key("waiting")
        .items_center()
        .gap(10.0)
        .transition(Transition::opacity())
        .child(ui::spinner(p, "spinner", 16.0))
        .child(text(reason).font(SMALL).color(p.muted))
}

fn waiting_for(stage: Stage) -> &'static str {
    match stage {
        Stage::Plug => "Looking for your phone",
        Stage::Unlock => "Waiting for you to unlock it",
        Stage::Trust => "Waiting for you to tap Trust",
        Stage::AllowDebugging => "Waiting for you to tap Allow",
        Stage::DeveloperMode | Stage::Start => "Almost there",
    }
}

fn advance(s: &mut State) {
    if s.screen == Screen::Pairing {
        s.begin_setup();
    } else {
        s.next();
    }
}

fn primary_action(s: &State) -> Option<(&'static str, &'static str)> {
    match s.screen {
        Screen::Welcome => Some(("start", "Get started")),
        Screen::Devices | Screen::Connection => Some(("continue", "Continue")),
        Screen::Guide(_) if s.device == Device::Computer => Some(("sync", "Start syncing")),
        Screen::Guide(0) => Some(("developer", "Continue")),
        Screen::Guide(_) => Some(("debugging", "It's on")),
        Screen::Pairing if s.failure.is_some() => Some(("retry", "Try again")),
        Screen::Pairing if s.stage == Stage::DeveloperMode => {
            Some(("resume", "It's on, keep going"))
        }
        Screen::Done if s.arrived || !s.device.is_phone() => Some(("finish", "Finish")),
        Screen::Done => Some(("skip", "Skip the test")),
        _ => None,
    }
}

fn content(s: &State, p: &Palette) -> Vec<El> {
    match s.screen {
        Screen::Launch | Screen::Logo | Screen::Home | Screen::Settings => vec![],
        Screen::MissingCli => missing_cli(s, p),
        Screen::Welcome => welcome(p),
        Screen::Devices => devices(s, p),
        Screen::Connection => connection(s, p),
        Screen::Guide(0) if s.device == Device::Computer => computers(p),
        Screen::Guide(0) => vec![intro(
            p,
            "Tap Build number 7 times",
            "Open Settings, then About phone. On some phones it's under Software information. Enter your PIN if asked.",
        )],
        Screen::Guide(_) => vec![
            intro(
                p,
                "Turn on USB debugging",
                "Search Settings for Developer options, then turn on USB debugging and tap OK.",
            ),
            note(
                p,
                "It lets UClip sync without installing an app on your phone.",
            ),
        ],
        Screen::Pairing => pairing(s, p),
        Screen::Done => done(s, p),
    }
}

fn intro(p: &Palette, title: &str, detail: &str) -> El {
    col()
        .w_full()
        .gap(12.0)
        .child(headline(p, title))
        .child(body(p, detail))
}

fn missing_cli(s: &State, p: &Palette) -> Vec<El> {
    vec![
        intro(
            p,
            "First, install uclip",
            "This window drives the uclip command, and there isn't a working copy on this computer yet. Run this in a terminal:",
        ),
        ui::command(s, p, "install", INSTALL_COMMAND),
        row()
            .w_full()
            .justify_center()
            .child(waiting(p, "This page moves on once it's installed.")),
    ]
}

fn welcome(p: &Palette) -> Vec<El> {
    vec![
        intro(
            p,
            "Copy here.\nPaste there.",
            "UClip gives your computer and your phone one shared clipboard. There's nothing to install on the phone and no account to create.",
        ),
        note(p, "Prefer the terminal? uclip setup does the same thing."),
    ]
}

fn devices(s: &State, p: &Palette) -> Vec<El> {
    let pick = |device: Device| move |s: &mut State| s.device = device;
    vec![
        headline(p, "What are you syncing with?"),
        col()
            .w_full()
            .gap(10.0)
            .role("radiogroup")
            .label("Device to sync")
            .child(
                ui::choice(
                    p,
                    "iphone",
                    ui::glyph(p, Glyph::IPhone),
                    "iPhone",
                    "Needs a USB cable once",
                    s.device == Device::IPhone,
                )
                .on_press(pick(Device::IPhone)),
            )
            .child(
                ui::choice(
                    p,
                    "android",
                    ui::glyph(p, Glyph::Android),
                    "Android phone",
                    "Android 10 or newer, USB cable once",
                    s.device == Device::Android,
                )
                .on_press(pick(Device::Android)),
            )
            .child(
                ui::choice(
                    p,
                    "computer",
                    ui::glyph(p, Glyph::Computer),
                    "Another computer",
                    "Linux, macOS or Windows over Tailscale",
                    s.device == Device::Computer,
                )
                .on_press(pick(Device::Computer)),
            ),
        note(p, "You can add the others later."),
    ]
}

fn connection(s: &State, p: &Palette) -> Vec<El> {
    let pick = |link: Link| move |s: &mut State| s.link = link;
    let (wifi, caution) = match s.device {
        Device::Android => (
            "Unplug after setup. Run setup again after each phone restart.",
            "Pair only with a computer you trust, and use Wi-Fi only on networks you trust. It keeps Android debugging reachable until the phone restarts.",
        ),
        _ => (
            "Unplug after setup and sync over your local network.",
            "Pair only with a computer you trust. Pairing also gives it access to other data on your phone.",
        ),
    };
    vec![
        headline(p, "Choose a connection"),
        col()
            .w_full()
            .gap(10.0)
            .role("radiogroup")
            .label("Connection")
            .child(
                ui::choice(
                    p,
                    "wifi",
                    ui::glyph(p, Glyph::Wifi),
                    "Wi-Fi and USB",
                    wifi,
                    s.link == Link::Wifi,
                )
                .on_press(pick(Link::Wifi)),
            )
            .child(
                ui::choice(
                    p,
                    "usb",
                    ui::glyph(p, Glyph::Cable),
                    "USB only",
                    "Syncs only while the cable is plugged in.",
                    s.link == Link::Usb,
                )
                .on_press(pick(Link::Usb)),
            ),
        note(p, caution),
    ]
}

fn computers(p: &Palette) -> Vec<El> {
    vec![
        intro(
            p,
            "Connect your computers",
            "UClip finds them over Tailscale, a private network between your own devices. Install it on each computer and sign in with the same account.",
        ),
        note(p, "Set up UClip on each one too, here or with uclip setup."),
    ]
}

fn pairing(s: &State, p: &Palette) -> Vec<El> {
    if let Some(failure) = &s.failure {
        return vec![
            headline(p, "That didn't work").live_region(LiveRegion::Polite),
            problem(s, p, failure),
        ];
    }
    let title = match s.stage {
        Stage::Plug => format!("Plug in your {}", s.device.name()),
        Stage::Unlock => "Unlock your iPhone".into(),
        Stage::Trust => "Tap Trust".into(),
        Stage::AllowDebugging => "Tap Allow".into(),
        Stage::DeveloperMode => "Turn on Developer Mode".into(),
        Stage::Start => "Starting sync".into(),
    };
    vec![
        intro(p, &title, hint(s.stage))
            .key(title)
            .live_region(LiveRegion::Polite)
            .transition(Transition::opacity()),
    ]
}

fn hint(stage: Stage) -> &'static str {
    match stage {
        Stage::Plug => "Use a cable that carries data, and keep the phone unlocked.",
        Stage::Unlock => "Enter your passcode, then tap Trust when it asks.",
        Stage::Trust => {
            "Your iPhone may ask for its passcode. If it already trusts this computer, just wait."
        }
        Stage::AllowDebugging => {
            "Unlock the phone and check Always allow from this computer first."
        }
        Stage::DeveloperMode => {
            "In Settings, open Privacy & Security, then Developer Mode. Turn it on and restart. Then unlock the phone, tap Enable and keep it plugged in."
        }
        Stage::Start => "Setting up the background service.",
    }
}

fn problem(s: &State, p: &Palette, failure: &Failure) -> El {
    let mut details = col().key("problem").w_full().gap(16.0).child(
        text(failure.message.clone())
            .font(BODY)
            .color(p.danger)
            .align(Align::Center)
            .wrap()
            .w_full()
            .selectable(true)
            .live_region(LiveRegion::Assertive),
    );
    if let Some(fix) = &failure.fix {
        details = details.child(note(p, fix.hint));
        if let Some(command) = &fix.command {
            details = details.child(ui::command(s, p, "fix", command));
        }
    }
    details
}

fn task(
    p: &Palette,
    done: bool,
    key: &str,
    title: &str,
    detail: &str,
    pending: El,
    action: Option<El>,
) -> El {
    let marker = if done {
        ui::check(p, "done", 22.0)
    } else {
        pending
    };
    row()
        .key(key)
        .w_full()
        .gap(14.0)
        .padding(16.0)
        .radius(16.0)
        .items_start()
        .border(1.0, if done { p.signal.alpha(0.5) } else { p.rule })
        .child(marker)
        .child(
            col()
                .grow(1.0)
                .min_w(0.0)
                .gap(3.0)
                .child(text(title).font(STRONG).color(p.ink).wrap().w_full())
                .child(small(p, detail))
                .children(action.map(|action| row().pt(9.0).child(action))),
        )
}

fn done(s: &State, p: &Palette) -> Vec<El> {
    if s.device == Device::Computer {
        return done_computer(s, p);
    }
    let name = s.device.name();
    let connecting = s.connected(s.device) == Some(false);
    let title = if s.arrived { "It works" } else { "Now try it" };
    let detail = match (s.arrived, connecting, s.link) {
        (true, _, _) => format!(
            "Your {name} and this computer share a clipboard now. UClip keeps running in the background after you close this window."
        ),
        (_, true, _) => format!(
            "Connecting to your {name}. Keep it plugged in and unlocked. The first time can take a minute."
        ),
        (_, _, Link::Wifi) => {
            "You can unplug the cable. Keep both devices on the same network.".into()
        }
        (_, _, Link::Usb) => "Keep the cable plugged in while you sync.".into(),
    };
    let heading = col()
        .w_full()
        .gap(12.0)
        .child(
            headline(p, title)
                .key(title)
                .live_region(LiveRegion::Polite)
                .transition(Transition::opacity()),
        )
        .child(
            body(p, &detail)
                .key(detail)
                .transition(Transition::opacity()),
        );
    let receive = task(
        p,
        s.arrived,
        "receive",
        &format!("Copy any text on your {name}"),
        if s.arrived {
            "It's on this computer's clipboard. Paste it anywhere."
        } else {
            "It lands on this computer's clipboard."
        },
        ui::spinner(p, "waiting", 22.0),
        None,
    );
    vec![
        heading,
        col()
            .w_full()
            .gap(10.0)
            .child(receive)
            .child(send_task(s, p, name))
            .children(notice(p, s.notice.as_ref())),
    ]
}

fn send_task(s: &State, p: &Palette, name: &str) -> El {
    let action = ui::secondary(p, "greet", &format!("Copy \u{201c}{GREETING}\u{201d}"))
        .h(36.0)
        .px(15.0)
        .on_press(State::send_greeting);
    let ready = s.snapshot.daemon.is_some() && s.connected(s.device) != Some(false);
    let detail = if s.greeted {
        format!("Sent. Long-press a text field on your {name} and paste.")
    } else if ready {
        "Then send something the other way.".into()
    } else {
        format!("You can try this once your {name} connects.")
    };
    let idle = el()
        .key("idle")
        .size(22.0, 22.0)
        .radius(11.0)
        .border(1.5, p.rule);
    task(
        p,
        s.greeted,
        "send",
        &format!("Paste on your {name}"),
        &detail,
        idle,
        ready.then_some(action),
    )
}

fn done_computer(s: &State, p: &Palette) -> Vec<El> {
    let reachable = s
        .snapshot
        .peers()
        .iter()
        .filter(|peer| peer.reachable)
        .count();
    let detail = match reachable {
        0 => "This computer is ready. Now run the same setup on your other one:".to_owned(),
        1 => "Found one other computer. Copy on either one and paste on the other.".to_owned(),
        count => {
            format!("Found {count} other computers. Copy on any of them and paste on the rest.")
        }
    };
    let mut blocks = vec![intro(p, "Sync is running", &detail)];
    if reachable == 0 {
        blocks.push(ui::command(s, p, "other", "uclip setup"));
    } else {
        blocks.push(device_list(p, peer_rows(s, p)));
    }
    blocks
}

fn device_list(p: &Palette, rows: impl IntoIterator<Item = El>) -> El {
    let mut list = col()
        .key("devices")
        .w_full()
        .radius(14.0)
        .border(1.0, p.rule);
    for (index, row) in rows.into_iter().enumerate() {
        if index > 0 {
            list = list.child(el().w_full().h(1.0).fill(p.rule));
        }
        list = list.child(row);
    }
    list
}

fn peer_rows(s: &State, p: &Palette) -> impl Iterator<Item = El> {
    s.snapshot.peers().iter().map(|peer| {
        let os = match peer.os.to_lowercase().as_str() {
            "macos" | "darwin" => "macOS",
            "windows" => "Windows",
            "linux" => "Linux",
            _ => "Computer",
        };
        let state = if peer.reachable {
            "connected"
        } else {
            "not running UClip"
        };
        device_row(
            p,
            &peer.address,
            Glyph::Computer,
            &peer.host_name,
            &format!("{os}, {state}"),
            peer.reachable,
            None,
        )
    })
}

fn status_line(p: &Palette, online: bool, status: &str) -> El {
    row()
        .gap(7.0)
        .items_center()
        .child(
            el().key("light")
                .size(7.0, 7.0)
                .radius(3.5)
                .fill(if online { p.signal } else { p.faint }),
        )
        .child(text(status).font(SMALL).color(p.muted).truncate())
}

fn device_row(
    p: &Palette,
    key: &str,
    icon: Glyph,
    title: &str,
    detail: &str,
    online: bool,
    control: Option<El>,
) -> El {
    row()
        .key(key)
        .w_full()
        .items_center()
        .gap(14.0)
        .px(16.0)
        .py(13.0)
        .child(ui::glyph(p, icon))
        .child(
            col()
                .grow(1.0)
                .min_w(0.0)
                .gap(1.0)
                .child(text(title).font(STRONG).color(p.ink).truncate())
                .child(status_line(p, online, detail)),
        )
        .children(control)
}

fn phone_row(s: &State, p: &Palette, device: Device, phone: &Phone) -> El {
    let running = s.snapshot.daemon.is_some();
    let connected = s.connected(device);
    let detail = match (running, phone.enabled, connected, phone.wifi) {
        (false, ..) => "Sync is paused",
        (_, false, ..) => "Paused",
        (_, _, Some(true), true) => "Connected",
        (_, _, Some(true), false) => "Connected by USB",
        (_, _, Some(false), true) => "Waiting. Unlock it on the same network",
        (_, _, Some(false), false) => "Waiting. Plug it in and unlock it",
        (_, _, None, true) => "Paired for Wi-Fi and USB",
        (_, _, None, false) => "Paired for USB",
    };
    let (key, title, icon) = match device {
        Device::Android => ("android", "Android phone", Glyph::Android),
        _ => ("iphone", "iPhone", Glyph::IPhone),
    };
    let on = phone.enabled;
    let control = running.then(|| {
        ui::toggle(p, "sync", &format!("Sync with {title}"), on)
            .on_press(move |s: &mut State| s.set_phone(device, !on))
    });
    let online = running && on && connected.unwrap_or(false);
    device_row(p, key, icon, title, detail, online, control)
}

fn app(s: &State, p: &Palette, width: f32, height: f32) -> El {
    let (left, column) = home_column(width);
    let running = s.snapshot.daemon.is_some();
    let settings_open = s.screen == Screen::Settings;
    let set_up = s.snapshot.is_set_up();
    let status = if running { "Syncing" } else { "Paused" };
    let name = col()
        .ml(42.0)
        .grow(1.0)
        .min_w(0.0)
        .child(text("UClip").font(STRONG).color(p.ink))
        .children(set_up.then(|| {
            status_line(p, running, status)
                .key("status")
                .live_region(LiveRegion::Polite)
        }));
    let sync = set_up.then(|| {
        let button = if running {
            ui::secondary(p, "sync", "Pause").label("Pause sync")
        } else {
            ui::filled(p, "sync", "Resume sync")
        };
        button
            .h(34.0)
            .px(14.0)
            .on_press(move |s: &mut State| s.set_sync(!running))
    });
    let header = row()
        .absolute(left, 0.0)
        .size(column, HEADER)
        .items_center()
        .gap(12.0)
        .child(name)
        .children(sync)
        .child(ui::gear(p, settings_open).on_press(State::toggle_settings));
    let (key, blocks, problem) = if settings_open {
        let problem = s.notice.as_ref().or(s.update_problem.as_ref());
        ("settings-page", settings_blocks(s, p), problem)
    } else {
        ("home-page", home_blocks(s, p), s.notice.as_ref())
    };
    let page = col().w(column).gap(14.0).py(28.0).children(
        blocks
            .into_iter()
            .chain(s.can_restart().then(|| restart(p)))
            .chain(notice(p, problem))
            .enumerate()
            .map(|(index, block)| rise(block, index)),
    );
    el().size(width, height)
        .child(header)
        .child(el().absolute(0.0, HEADER).size(width, 1.0).fill(p.rule))
        .child(
            col()
                .key(key)
                .absolute(0.0, HEADER + 1.0)
                .size(width, (height - HEADER - 1.0).max(0.0))
                .items_center()
                .scroll(ScrollSpec::default())
                .child(page),
        )
}

fn notice(p: &Palette, message: Option<&String>) -> Option<El> {
    message.map(|notice| {
        small(p, notice)
            .key("notice")
            .color(p.danger)
            .selectable(true)
            .live_region(LiveRegion::Assertive)
    })
}

fn restart(p: &Palette) -> El {
    row()
        .key("restart")
        .w_full()
        .items_center()
        .gap(12.0)
        .px(16.0)
        .py(12.0)
        .radius(14.0)
        .fill(p.panel)
        .border(1.0, p.rule)
        .child(
            text("UClip is updated. Restart the app to use the new version.")
                .font(SMALL)
                .color(p.ink)
                .wrap()
                .grow(1.0)
                .min_w(0.0)
                .live_region(LiveRegion::Polite),
        )
        .child(
            ui::secondary(p, "restart-app", "Restart")
                .h(34.0)
                .px(14.0)
                .on_press(State::restart),
        )
}

fn home_blocks(s: &State, p: &Palette) -> Vec<El> {
    let title = row()
        .w_full()
        .items_center()
        .justify_between()
        .child(text("Devices").font(TITLE).color(p.ink))
        .child(ui::plus(p, "add", "Add device").on_press(State::add_device));
    let phones = [
        (Device::IPhone, &s.snapshot.iphone),
        (Device::Android, &s.snapshot.android),
    ];
    let mut rows: Vec<El> = phones
        .into_iter()
        .filter_map(|(device, phone)| Some(phone_row(s, p, device, phone.as_ref()?)))
        .collect();
    rows.extend(peer_rows(s, p));
    let devices = if rows.is_empty() {
        small(
            p,
            "No other devices yet. Select + to add a phone, or set up UClip on another computer.",
        )
    } else {
        let strength = if s.snapshot.daemon.is_some() {
            1.0
        } else {
            0.55
        };
        device_list(p, rows.into_iter().map(|row| row.opacity(strength)))
    };
    let summary = match &s.snapshot.daemon {
        None => "Nothing leaves this computer while sync is paused.".to_owned(),
        Some(daemon) => match (daemon.stats.sent_count, daemon.stats.received_count) {
            (0, 0) => "Copy something and it shows up on your other devices.".to_owned(),
            (sent, received) => {
                format!("{sent} copied here, {received} received since sync started.")
            }
        },
    };
    vec![title, devices, small(p, &summary)]
}

fn settings_blocks(s: &State, p: &Palette) -> Vec<El> {
    let title = row()
        .w_full()
        .items_center()
        .justify_between()
        .child(text("Settings").font(TITLE).color(p.ink))
        .child(
            ui::secondary(p, "close-settings", "Done")
                .h(34.0)
                .px(14.0)
                .on_press(State::back),
        );
    let at_login = s.snapshot.starts_at_login;
    let automatic = s.snapshot.updates_itself;
    let start = s.snapshot.installed.then(|| {
        setting_row(
            p,
            "start",
            "Start sync when you log in",
            small(
                p,
                "Sync runs in the background, even when this window is closed.",
            ),
            Some(
                ui::toggle(p, "toggle", "Start sync when you log in", at_login)
                    .on_press(move |s: &mut State| s.set_start_at_login(!at_login)),
            ),
        )
    });
    let updates = s.packaged().then(|| {
        setting_row(
            p,
            "updates",
            "Install updates automatically",
            small(p, "Check for a new version every day and install it."),
            Some(
                ui::toggle(p, "toggle", "Install updates automatically", automatic)
                    .on_press(move |s: &mut State| s.set_automatic_updates(!automatic)),
            ),
        )
    });
    let rows = start.into_iter().chain(updates).chain([version_row(s, p)]);
    vec![title, device_list(p, rows)]
}

fn setting_row(p: &Palette, key: &str, title: &str, detail: El, control: Option<El>) -> El {
    row()
        .key(key)
        .w_full()
        .min_h(68.0)
        .items_center()
        .gap(16.0)
        .px(16.0)
        .py(13.0)
        .child(
            col()
                .grow(1.0)
                .min_w(0.0)
                .gap(1.0)
                .child(text(title).font(STRONG).color(p.ink).wrap())
                .child(detail),
        )
        .children(control)
}

fn version_row(s: &State, p: &Palette) -> El {
    let title = format!("UClip {}", s.version());
    let action = |key: &str, label: &str| ui::secondary(p, key, label).h(34.0).px(14.0);
    let (detail, control) = if s.can_restart() {
        ("A newer version is installed.".to_owned(), None)
    } else if !s.packaged() {
        ("Built from source.".to_owned(), None)
    } else {
        match &s.update {
            Update::Unchecked => (
                "Installed on this computer.".to_owned(),
                Some(action("check", "Check for updates").on_press(State::check_for_update)),
            ),
            Update::Checking => (
                "Checking for updates...".to_owned(),
                Some(ui::spinner(p, "busy", 18.0)),
            ),
            Update::Current => (
                "You have the latest version.".to_owned(),
                Some(action("check", "Check again").on_press(State::check_for_update)),
            ),
            Update::Available(version) => (
                format!("{version} is available."),
                Some(action("install", "Install").on_press(State::install_update)),
            ),
            Update::Installing(version) => (
                format!("Installing {version}..."),
                Some(ui::spinner(p, "busy", 18.0)),
            ),
        }
    };
    let detail = small(p, &detail).live_region(LiveRegion::Polite);
    setting_row(p, "version", &title, detail, control)
}
