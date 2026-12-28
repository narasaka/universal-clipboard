use rune::tok::TextStyle;
use rune::{Align, Color, El, LineCap, Sequence, Shape, Transition, canvas, col, el, row, text};

use crate::motion;
use crate::pairing::Device;
use crate::theme::{Palette, SETTLE};

pub const WIDTH: f32 = 200.0;
pub const HEIGHT: f32 = 410.0;
const BEZEL: f32 = 8.0;
const SCREEN_WIDTH: f32 = WIDTH - 2.0 * BEZEL;
const SCREEN_HEIGHT: f32 = HEIGHT - 2.0 * BEZEL;
const SWITCH: [f32; 2] = [32.0, 18.0];

const HEADING: TextStyle = TextStyle::new(17.0, 650.0).lh(21.0);
const ROW: TextStyle = TextStyle::new(11.5, 450.0).lh(15.0);
const ALERT: TextStyle = TextStyle::new(13.0, 600.0).lh(17.0);
const FINE: TextStyle = TextStyle::new(10.5, 400.0).lh(14.0);
const CLOCK: TextStyle = TextStyle::new(46.0, 500.0).lh(52.0).tracking(-1.0);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum View {
    Notes,
    BuildNumber,
    UsbDebugging,
    Plug,
    Connected,
    Unlock,
    Trust,
    AllowDebugging,
    DeveloperMode,
}

pub fn phone(p: &Palette, device: Device, view: View) -> El {
    let android = device == Device::Android;
    let outer = if android { 27.0 } else { 36.0 };
    let camera = if android {
        el().size(10.0, 10.0)
            .radius(5.0)
            .absolute((SCREEN_WIDTH - 10.0) / 2.0, 9.0)
    } else {
        el().size(56.0, 16.0)
            .radius(8.0)
            .absolute((SCREEN_WIDTH - 56.0) / 2.0, 8.0)
    };
    let face = el()
        .key("face")
        .absolute(BEZEL, BEZEL)
        .size(SCREEN_WIDTH, SCREEN_HEIGHT)
        .radius(outer - BEZEL)
        .clip_rounded(outer - BEZEL)
        .fill(p.screen)
        .motion(SETTLE)
        .child(
            el().key(format!("{view:?}"))
                .absolute(0.0, 0.0)
                .size(SCREEN_WIDTH, SCREEN_HEIGHT)
                .transition(Transition::opacity())
                .child(content(p, view)),
        )
        .child(camera.key("camera").fill(p.shell).motion(SETTLE));
    el().size(WIDTH, HEIGHT)
        .radius(outer)
        .fill(p.paper)
        .border(2.0, p.shell)
        .motion(SETTLE)
        .child(face)
}

fn content(p: &Palette, view: View) -> El {
    match view {
        View::Notes => notes(p),
        View::BuildNumber => build_number(p),
        View::UsbDebugging => usb_debugging(p),
        View::Plug | View::Connected | View::Unlock => locked(p),
        View::Trust => trust(p),
        View::AllowDebugging => allow_debugging(p),
        View::DeveloperMode => developer_mode(p),
    }
}

fn page() -> El {
    el().size(SCREEN_WIDTH, SCREEN_HEIGHT)
}

fn line(p: &Palette, width: f32) -> El {
    el().size(width, 7.0).radius(3.5).fill(p.ink.alpha(0.13))
}

pub fn clip_lines(first: f32, second: f32) -> El {
    col()
        .gap(6.0)
        .child(el().size(first, 5.0).radius(2.5).fill(Color::WHITE))
        .child(
            el().size(second, 5.0)
                .radius(2.5)
                .fill(Color::WHITE.alpha(0.65)),
        )
}

fn arrived_line(p: &Palette, width: f32, height: f32) -> El {
    el().key("arrival")
        .size(width, height)
        .radius(9.0)
        .px(12.0)
        .items_center()
        .fill(p.blue)
        .child(clip_lines(width * 0.6, width * 0.36))
        .sequence(motion::arrival())
}

fn notes(p: &Palette) -> El {
    page().child(
        col()
            .absolute(18.0, 52.0)
            .w(SCREEN_WIDTH - 36.0)
            .gap(13.0)
            .child(el().size(84.0, 13.0).radius(6.5).fill(p.ink.alpha(0.3)))
            .child(line(p, 142.0))
            .child(line(p, 118.0))
            .child(line(p, 134.0))
            .child(arrived_line(p, 148.0, 58.0))
            .child(line(p, 128.0))
            .child(line(p, 92.0)),
    )
}

fn settings(p: &Palette, title: &str, rows: impl IntoIterator<Item = El>) -> El {
    page().child(
        col()
            .absolute(14.0, 46.0)
            .w(SCREEN_WIDTH - 28.0)
            .gap(14.0)
            .child(text(title).font(HEADING).color(p.ink))
            .child(
                col()
                    .w_full()
                    .radius(14.0)
                    .clip_rounded(14.0)
                    .fill(p.ink.alpha(0.06))
                    .children(rows),
            ),
    )
}

fn setting(p: &Palette, label: &str, trailing: El) -> El {
    row()
        .w_full()
        .h(44.0)
        .px(12.0)
        .items_center()
        .justify_between()
        .child(text(label).font(ROW).color(p.ink))
        .child(trailing)
}

fn value(p: &Palette, content: &str) -> El {
    text(content).font(FINE).color(p.muted)
}

fn finger(p: &Palette, x: f32, y: f32, sequence: Sequence) -> El {
    el().key("finger")
        .absolute(x - 15.0, y - 15.0)
        .size(30.0, 30.0)
        .radius(15.0)
        .fill(p.blue.alpha(0.26))
        .border(1.0, p.blue.alpha(0.7))
        .sequence(sequence)
}

fn still_switch(p: &Palette) -> El {
    el().size(SWITCH[0], SWITCH[1])
        .radius(9.0)
        .fill(p.ink.alpha(0.16))
        .child(
            el().absolute(2.0, 2.0)
                .size(14.0, 14.0)
                .radius(7.0)
                .fill(Color::WHITE),
        )
}

fn moving_switch(p: &Palette) -> El {
    el().size(SWITCH[0], SWITCH[1])
        .radius(9.0)
        .fill(p.ink.alpha(0.16))
        .child(
            el().key("on")
                .absolute(0.0, 0.0)
                .size(SWITCH[0], SWITCH[1])
                .radius(9.0)
                .fill(p.blue)
                .sequence(motion::switch_fill()),
        )
        .child(
            el().key("knob")
                .absolute(2.0, 2.0)
                .size(14.0, 14.0)
                .radius(7.0)
                .fill(Color::WHITE)
                .sequence(motion::switch_knob()),
        )
}

fn build_number(p: &Palette) -> El {
    settings(
        p,
        "About phone",
        [
            setting(p, "Android version", value(p, "16")),
            setting(p, "Build number", value(p, "BP4A.26")).fill(p.ink.alpha(0.06)),
        ],
    )
    .child(finger(p, 92.0, 147.0, motion::seven_taps()))
    .child(
        row()
            .absolute(0.0, 184.0)
            .w(SCREEN_WIDTH)
            .justify_center()
            .gap(6.0)
            .children((0..motion::TAPS).map(|tap| {
                el().size(9.0, 9.0)
                    .radius(4.5)
                    .fill(p.ink.alpha(0.14))
                    .child(
                        el().key("lit")
                            .size(9.0, 9.0)
                            .radius(4.5)
                            .fill(p.blue)
                            .sequence(motion::tap_count(tap)),
                    )
            })),
    )
}

fn usb_debugging(p: &Palette) -> El {
    settings(
        p,
        "Developer options",
        [
            setting(p, "Stay awake", still_switch(p)),
            setting(p, "USB debugging", moving_switch(p)).fill(p.ink.alpha(0.06)),
            setting(p, "Show taps", still_switch(p)),
        ],
    )
    .child(finger(p, 143.0, 147.0, motion::tap()))
}

fn developer_mode(p: &Palette) -> El {
    settings(
        p,
        "Security",
        [setting(p, "Developer Mode", moving_switch(p)).fill(p.ink.alpha(0.06))],
    )
    .child(finger(p, 143.0, 103.0, motion::tap()))
    .child(
        el().key("restart")
            .absolute(18.0, 72.0)
            .sequence(motion::after_switch())
            .child(
                alert(
                    p,
                    "Turn on Developer Mode?",
                    "Your iPhone needs to restart.",
                )
                .child(rule(p))
                .child(answer(p, "Restart", true)),
            ),
    )
}

fn locked(p: &Palette) -> El {
    let padlock = Shape::new()
        .stroke_svg(
            "M8 11V8a4 4 0 0 1 8 0v3 M7 11h10a1 1 0 0 1 1 1v7a1 1 0 0 1-1 1H7a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1Z",
            1.8,
            LineCap::Round,
            p.ink,
        )
        .view_box(24.0, 24.0);
    page().child(
        col()
            .absolute(0.0, 44.0)
            .w(SCREEN_WIDTH)
            .items_center()
            .gap(4.0)
            .child(canvas(padlock).size(22.0, 22.0))
            .child(text("9:41").font(CLOCK).color(p.ink)),
    )
}

fn alert(p: &Palette, title: &str, detail: &str) -> El {
    col()
        .w(SCREEN_WIDTH - 36.0)
        .radius(18.0)
        .fill(p.raised)
        .border(1.0, p.rule)
        .child(
            col()
                .w_full()
                .px(12.0)
                .py(14.0)
                .gap(5.0)
                .child(
                    text(title)
                        .font(ALERT)
                        .color(p.ink)
                        .align(Align::Center)
                        .wrap()
                        .w_full(),
                )
                .child(
                    text(detail)
                        .font(FINE)
                        .color(p.muted)
                        .align(Align::Center)
                        .wrap()
                        .w_full(),
                ),
        )
}

fn rule(p: &Palette) -> El {
    el().w_full().h(1.0).fill(p.rule)
}

fn answer(p: &Palette, label: &str, emphasised: bool) -> El {
    let color = if emphasised { p.blue } else { p.muted };
    row()
        .w_full()
        .h(38.0)
        .center()
        .child(text(label).font(ALERT).color(color))
}

fn trust(p: &Palette) -> El {
    locked(p).child(
        el().absolute(18.0, 158.0).child(
            alert(
                p,
                "Trust This Computer?",
                "Your settings and data will be accessible when connected.",
            )
            .child(rule(p))
            .child(answer(p, "Trust", true))
            .child(rule(p))
            .child(answer(p, "Don't Trust", false))
            .child(finger(p, 74.0, 130.0, motion::tap())),
        ),
    )
}

fn allow_debugging(p: &Palette) -> El {
    let ticked = el().size(13.0, 13.0).radius(3.5).fill(p.blue).child(
        canvas(
            Shape::new()
                .stroke_svg("M6 12.5 10 16.5 18 8", 3.0, LineCap::Round, Color::WHITE)
                .view_box(24.0, 24.0),
        )
        .size(13.0, 13.0),
    );
    locked(p).child(
        el().absolute(18.0, 158.0).child(
            alert(p, "Allow USB debugging?", "From this computer")
                .child(
                    row()
                        .w_full()
                        .px(12.0)
                        .h(24.0)
                        .items_center()
                        .justify_center()
                        .gap(6.0)
                        .child(ticked)
                        .child(text("Always allow").font(FINE).color(p.ink)),
                )
                .child(
                    row()
                        .w_full()
                        .px(12.0)
                        .py(4.0)
                        .child(answer(p, "Cancel", false).w(62.0))
                        .child(answer(p, "Allow", true).w(62.0))
                        .child(finger(p, 105.0, 23.0, motion::tap())),
                ),
        ),
    )
}
