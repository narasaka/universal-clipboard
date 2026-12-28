use rune::{El, Transition, col, el, row};

use crate::motion::{self, LAPTOP_CLIP, PHONE_CLIP};
use crate::pairing::{Device, Stage};
use crate::phone::{self, View, clip_lines};
use crate::state::{Screen, State};
use crate::theme::{Palette, TRAVEL};

const PEEK: [f32; 2] = [220.0, 200.0];
const PEEK_SCALE: f32 = 0.85;
const FADE: f32 = 34.0;

const PAIR: [f32; 2] = [220.0, 112.0];
const PAIR_SCALE: f32 = 0.42;
const PAIR_CANVAS: [f32; 2] = [500.0, 264.0];
const LAPTOP: [f32; 2] = [320.0, 196.0];
const CLIP: [f32; 2] = [108.0, 38.0];

pub fn scene(s: &State, p: &Palette) -> Option<El> {
    let art = match s.screen {
        Screen::Welcome => pair(p),
        Screen::Guide(_) if s.device == Device::Computer => return None,
        Screen::Guide(0) => peek(p, s.device, View::BuildNumber),
        Screen::Guide(_) => peek(p, s.device, View::UsbDebugging),
        Screen::Pairing if s.failure.is_some() => return None,
        Screen::Pairing => match s.stage {
            Stage::Plug => peek(p, s.device, View::Plug),
            Stage::Unlock => peek(p, s.device, View::Unlock),
            Stage::Trust => peek(p, s.device, View::Trust),
            Stage::AllowDebugging => peek(p, s.device, View::AllowDebugging),
            Stage::DeveloperMode => peek(p, s.device, View::DeveloperMode),
            Stage::Start if s.device.is_phone() => peek(p, s.device, View::Connected),
            Stage::Start => return None,
        },
        _ => return None,
    };
    Some(art)
}

fn top_of_phone(view: View) -> f32 {
    match view {
        View::Plug | View::Connected => 112.0 - phone::HEIGHT * PEEK_SCALE,
        View::Trust => -118.0,
        View::AllowDebugging => -108.0,
        _ => 6.0,
    }
}

fn peek(p: &Palette, device: Device, view: View) -> El {
    let top = top_of_phone(view);
    let scaled = [phone::WIDTH * PEEK_SCALE, phone::HEIGHT * PEEK_SCALE];
    let mut handset = el()
        .key("handset")
        .absolute(
            (PEEK[0] - phone::WIDTH) / 2.0,
            top - (phone::HEIGHT - scaled[1]) / 2.0,
        )
        .size(phone::WIDTH, phone::HEIGHT)
        .scale(PEEK_SCALE)
        .motion(TRAVEL);
    if !matches!(view, View::BuildNumber | View::UsbDebugging) {
        handset = handset.child(cable(p, view == View::Plug));
    }
    let above = el()
        .key("above")
        .absolute(0.0, 0.0)
        .size(PEEK[0], FADE)
        .gradient(p.paper, p.paper.alpha(0.0))
        .opacity(if top < 0.0 { 1.0 } else { 0.0 })
        .motion(TRAVEL);
    let below = el()
        .absolute(0.0, PEEK[1] - FADE)
        .size(PEEK[0], FADE)
        .gradient(p.paper.alpha(0.0), p.paper);
    el().key("peek")
        .size(PEEK[0], PEEK[1])
        .clip_rounded(0.0)
        .a11y_hidden()
        .transition(Transition::opacity())
        .child(handset.child(phone::phone(p, device, view)))
        .child(above)
        .child(below)
}

fn cable(p: &Palette, searching: bool) -> El {
    let connector = col()
        .key(if searching { "seeking" } else { "seated" })
        .absolute((phone::WIDTH - 60.0) / 2.0, phone::HEIGHT - 12.0)
        .w(60.0)
        .items_center()
        .child(el().size(14.0, 12.0).radius(3.0).fill(p.faint))
        .child(el().size(26.0, 30.0).radius(6.0).fill(p.muted))
        .child(el().size(5.0, 120.0).fill(p.faint));
    if searching {
        connector.sequence(motion::plug())
    } else {
        connector
    }
}

fn pair(p: &Palette) -> El {
    let canvas = el()
        .absolute(
            (PAIR[0] - PAIR_CANVAS[0]) / 2.0,
            (PAIR[1] - PAIR_CANVAS[1]) / 2.0,
        )
        .size(PAIR_CANVAS[0], PAIR_CANVAS[1])
        .scale(PAIR_SCALE)
        .child(el().absolute(6.0, 50.0).child(laptop(p)))
        .child(
            el().absolute(
                PHONE_CLIP[0] - phone::WIDTH / 2.0,
                PHONE_CLIP[1] - phone::HEIGHT / 2.0,
            )
            .size(phone::WIDTH, phone::HEIGHT)
            .scale(0.62)
            .child(phone::phone(p, Device::IPhone, View::Notes)),
        )
        .child(clip(p).sequence(motion::to_phone()));
    el().key("pair")
        .size(PAIR[0], PAIR[1])
        .a11y_hidden()
        .child(canvas)
}

fn clip(p: &Palette) -> El {
    row()
        .key("clip")
        .absolute(
            LAPTOP_CLIP[0] - CLIP[0] / 2.0,
            LAPTOP_CLIP[1] - CLIP[1] / 2.0,
        )
        .size(CLIP[0], CLIP[1])
        .px(12.0)
        .items_center()
        .radius(8.0)
        .fill(p.blue)
        .child(clip_lines(66.0, 40.0))
}

fn laptop(p: &Palette) -> El {
    let line = |width: f32| el().size(width, 8.0).radius(4.0).fill(p.ink.alpha(0.12));
    let screen = el()
        .size(280.0, 182.0)
        .radius(14.0)
        .fill(p.screen)
        .border(3.0, p.shell)
        .child(
            col()
                .absolute(24.0, 26.0)
                .gap(13.0)
                .child(line(176.0))
                .child(line(126.0))
                .child(line(150.0)),
        );
    col()
        .size(LAPTOP[0], LAPTOP[1])
        .items_center()
        .child(screen)
        .child(el().size(LAPTOP[0], 12.0).radius(6.0).fill(p.shell))
}
