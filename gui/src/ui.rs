use std::f32::consts::PI;

use rune::{
    Align, Color, Cursor, El, LineCap, LoopSpec, Shape, Spring, Transition, canvas, col, el, row,
    text,
};

use crate::backend::Backend;
use crate::state::State;
use crate::theme::{BODY, CODE, HEADLINE, LABEL, Palette, SETTLE, SMALL};

const STAGGER: f32 = 0.03;
const GEAR_PATH: &str = "M10.2 5.6 L10.4 2.9 L13.6 2.9 L13.8 5.6 L15.3 6.3 L17.3 4.5 L19.5 6.7 L17.7 8.7 L18.4 10.2 L21.1 10.4 L21.1 13.6 L18.4 13.8 L17.7 15.3 L19.5 17.3 L17.3 19.5 L15.3 17.7 L13.8 18.4 L13.6 21.1 L10.4 21.1 L10.2 18.4 L8.7 17.7 L6.7 19.5 L4.5 17.3 L6.3 15.3 L5.6 13.8 L2.9 13.6 L2.9 10.4 L5.6 10.2 L6.3 8.7 L4.5 6.7 L6.7 4.5 L8.7 6.3Z M12 9a3 3 0 0 1 0 6a3 3 0 0 1 0-6Z";
const PLUS_PATH: &str = "M12 5.5v13 M5.5 12h13";
const LOGO_PATH: &str = "M29 37V19.5a7.5 7.5 0 0 0-15 0V36a16 16 0 0 0 32 0V13m-7 7 7-7 7 7";

pub fn rise(content: El, index: usize) -> El {
    content
        .transition(Transition::offset(0.0, 6.0).combined(Transition::opacity()))
        .transition_motion(Spring::new(0.45, 0.0), Spring::new(0.15, 0.0))
        .enter_delay(0.05 + STAGGER * index as f32)
}

pub fn headline(p: &Palette, content: &str) -> El {
    text(content)
        .font(HEADLINE)
        .color(p.ink)
        .align(Align::Center)
        .wrap()
        .w_full()
}

pub fn body(p: &Palette, content: &str) -> El {
    text(content)
        .font(BODY)
        .color(p.muted)
        .align(Align::Center)
        .wrap()
        .w_full()
}

pub fn note(p: &Palette, content: &str) -> El {
    small(p, content).align(Align::Center)
}

pub fn small(p: &Palette, content: &str) -> El {
    text(content).font(SMALL).color(p.muted).wrap().w_full()
}

fn button(key: &str, label: &str, fill: Color, ink: Color) -> El {
    row()
        .key(key)
        .role("button")
        .label(label)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .h(42.0)
        .px(20.0)
        .radius(21.0)
        .center()
        .fill(fill)
        .press_scale(0.97)
        .child(text(label).font(LABEL).color(ink))
}

pub fn primary(p: &Palette, key: &str, label: &str) -> El {
    filled(p, key, label).default_button()
}

pub fn filled(p: &Palette, key: &str, label: &str) -> El {
    button(key, label, p.ink, p.paper)
        .hover_fill(p.ink.mix(p.paper, 0.12))
        .focus_ring(2.0, 3.0, p.blue)
}

pub fn secondary(p: &Palette, key: &str, label: &str) -> El {
    button(key, label, p.raised, p.ink)
        .border(1.0, p.rule)
        .hover_fill(p.rule)
        .focus_ring(2.0, 3.0, p.blue)
}

pub fn quiet(p: &Palette, key: &str, label: &str) -> El {
    button(key, label, p.paper.alpha(0.0), p.muted)
        .hover_fill(p.raised)
        .focus_ring(2.0, 3.0, p.blue)
}

pub fn gear(p: &Palette, on: bool) -> El {
    let ink = if on { p.ink } else { p.muted };
    symbol(p, "settings", "Settings", GEAR_PATH, ink)
        .checked(on)
        .radius(10.0)
        .fill(if on { p.panel } else { p.paper.alpha(0.0) })
        .hover_fill(p.panel)
}

pub fn plus(p: &Palette, key: &str, label: &str) -> El {
    symbol(p, key, label, PLUS_PATH, p.ink)
        .help(label)
        .radius(17.0)
        .fill(p.raised)
        .border(1.0, p.rule)
        .hover_fill(p.rule)
}

fn symbol(p: &Palette, key: &str, label: &str, path: &str, ink: Color) -> El {
    el().key(key)
        .role("button")
        .label(label)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .size(34.0, 34.0)
        .center()
        .focus_ring(2.0, 3.0, p.blue)
        .press_scale(0.95)
        .child(
            canvas(
                Shape::new()
                    .stroke_svg(path, 1.5, LineCap::Round, ink)
                    .view_box(24.0, 24.0),
            )
            .size(20.0, 20.0),
        )
}

pub fn logo(size: f32) -> El {
    let clip = Shape::new()
        .stroke_svg(LOGO_PATH, size * 6.0 / 64.0, LineCap::Round, Color::WHITE)
        .view_box(64.0, 64.0);
    el().size(size, size)
        .radius(size * 15.0 / 64.0)
        .linear_gradient(
            PI * 0.89,
            [(0.0, Color::srgb(0x338aff)), (1.0, Color::srgb(0x243ee0))],
        )
        .child(
            canvas(clip)
                .key("logo-clip")
                .w_full()
                .h_full()
                .transition(Transition::draw())
                .transition_motion(
                    rune::Curve::tween(0.85, rune::Easing::DRAW_ON),
                    Spring::new(0.2, 0.0),
                )
                .enter_delay(0.12),
        )
}

pub fn check(p: &Palette, key: &str, size: f32) -> El {
    let mark = Shape::new()
        .stroke_svg("M6.5 12.5 10.5 16.5 17.5 8.5", 2.4, LineCap::Round, p.paper)
        .view_box(24.0, 24.0);
    el().key(key)
        .size(size, size)
        .radius(size / 2.0)
        .fill(p.signal)
        .transition(Transition::opacity())
        .transition_motion(Spring::new(0.3, 0.0), Spring::new(0.2, 0.0))
        .child(
            canvas(mark)
                .key("mark")
                .w_full()
                .h_full()
                .transition(Transition::draw())
                .transition_motion(
                    rune::Curve::tween(0.32, rune::Easing::DRAW_ON),
                    Spring::new(0.2, 0.0),
                )
                .enter_delay(0.12),
        )
}

pub fn spinner(p: &Palette, key: &str, size: f32) -> El {
    let arc = Shape::new()
        .stroke_svg("M12 3 A9 9 0 0 1 21 12", 2.4, LineCap::Round, p.blue)
        .view_box(24.0, 24.0);
    el().key(key)
        .size(size, size)
        .radius(size / 2.0)
        .border(size * 0.1, p.rule)
        .child(
            canvas(arc)
                .w_full()
                .h_full()
                .looping(LoopSpec::rotation(0.9).essential(true)),
        )
}

pub fn toggle(p: &Palette, key: &str, label: &str, on: bool) -> El {
    el().key(key)
        .role("switch")
        .label(label)
        .checked(on)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .size(42.0, 25.0)
        .radius(12.5)
        .fill(if on { p.signal } else { p.rule })
        .focus_ring(2.0, 3.0, p.blue)
        .motion(SETTLE)
        .child(
            el().key("knob")
                .size(19.0, 19.0)
                .radius(9.5)
                .fill(if on { p.paper } else { p.muted })
                .absolute(if on { 20.0 } else { 3.0 }, 3.0),
        )
}

pub fn command(s: &State, p: &Palette, key: &str, line: &str) -> El {
    let copied = s.copied();
    let shown = line.to_owned();
    let copy = line.to_owned();
    row()
        .key(key)
        .role("button")
        .label(format!("Copy command: {line}"))
        .focusable(true)
        .cursor(Cursor::Pointer)
        .w_full()
        .items_center()
        .gap(12.0)
        .px(14.0)
        .py(11.0)
        .radius(12.0)
        .fill(p.panel)
        .border(1.0, p.rule)
        .hover_border(p.faint)
        .focus_ring(2.0, 3.0, p.blue)
        .child(
            text(shown)
                .font(CODE)
                .color(p.ink)
                .wrap()
                .max_lines(3)
                .grow(1.0)
                .min_w(0.0),
        )
        .child(
            text(if copied { "Copied" } else { "Copy" })
                .key(if copied { "copied" } else { "copy" })
                .font(LABEL)
                .color(if copied { p.signal } else { p.muted }),
        )
        .on_press(move |s: &mut State, tx: &mut rune::Tx| {
            if !matches!(s.backend, Backend::Demo(_)) {
                tx.copy(copy.clone());
            }
            s.note_copied();
            tx.wake_at(s.copied_until);
        })
}

pub fn choice(p: &Palette, key: &str, icon: El, title: &str, detail: &str, on: bool) -> El {
    let ring = if on { p.ink } else { p.rule };
    row()
        .key(key)
        .role("radio")
        .label(title)
        .checked(on)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .w_full()
        .items_center()
        .gap(14.0)
        .padding(14.0)
        .radius(16.0)
        .fill(if on { p.raised } else { p.paper })
        .border(if on { 1.5 } else { 1.0 }, ring)
        .hover_fill(p.raised)
        .press_scale(0.985)
        .focus_ring(2.0, 3.0, p.blue)
        .motion(SETTLE)
        .child(icon)
        .child(
            col()
                .grow(1.0)
                .min_w(0.0)
                .gap(1.0)
                .child(text(title).font(crate::theme::STRONG).color(p.ink))
                .child(small(p, detail)),
        )
        .child(
            el().size(20.0, 20.0)
                .radius(10.0)
                .border(1.5, if on { p.signal } else { p.rule })
                .children(on.then(|| check(p, "chosen", 20.0).absolute(0.0, 0.0))),
        )
}

pub enum Glyph {
    IPhone,
    Android,
    Computer,
    Wifi,
    Cable,
}

pub fn glyph(p: &Palette, kind: Glyph) -> El {
    let path = match kind {
        Glyph::IPhone => {
            "M8.5 3h7a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z M10.8 5.6h2.4"
        }
        Glyph::Android => {
            "M8 3h8a1.5 1.5 0 0 1 1.5 1.5v15A1.5 1.5 0 0 1 16 21H8a1.5 1.5 0 0 1-1.5-1.5v-15A1.5 1.5 0 0 1 8 3Z M12 5.7v.05 M10 18.4h4"
        }
        Glyph::Computer => {
            "M5.5 5h13A1.5 1.5 0 0 1 20 6.5V15H4V6.5A1.5 1.5 0 0 1 5.5 5Z M2.5 18.5h19"
        }
        Glyph::Wifi => {
            "M3.5 9.5a12.5 12.5 0 0 1 17 0 M6.6 13a8 8 0 0 1 10.8 0 M9.6 16.3a3.6 3.6 0 0 1 4.8 0 M12 19.4v.05"
        }
        Glyph::Cable => {
            "M12 21v-6 M8 9.5h8V12a3 3 0 0 1-3 3h-2a3 3 0 0 1-3-3Z M10 9.5V4.5 M14 9.5V4.5"
        }
    };
    el().size(40.0, 40.0)
        .radius(11.0)
        .fill(p.panel)
        .center()
        .child(
            canvas(
                Shape::new()
                    .stroke_svg(path, 1.6, LineCap::Round, p.ink)
                    .view_box(24.0, 24.0),
            )
            .size(23.0, 23.0),
        )
}

pub fn progress(p: &Palette, step: usize, total: usize) -> El {
    row()
        .key("progress")
        .gap(6.0)
        .items_center()
        .a11y_hidden()
        .children((0..total).map(|index| {
            el().key(format!("step-{index}"))
                .h(6.0)
                .w(if index == step { 22.0 } else { 6.0 })
                .radius(3.0)
                .fill(if index <= step { p.ink } else { p.rule })
                .motion(SETTLE)
        }))
}
