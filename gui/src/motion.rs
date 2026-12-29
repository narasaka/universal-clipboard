use std::sync::LazyLock;

use rune::{Beat, Easing, Sequence};

type Beats = LazyLock<Vec<Beat>>;

pub const LAPTOP_CLIP: [f32; 2] = [140.0, 174.0];
pub const PHONE_CLIP: [f32; 2] = [420.0, 132.0];
const LEAVE: f64 = 0.7;
const ARRIVE: f64 = 2.1;

static TO_PHONE: Beats = LazyLock::new(|| {
    let (x, y) = (
        PHONE_CLIP[0] - LAPTOP_CLIP[0],
        PHONE_CLIP[1] - LAPTOP_CLIP[1],
    );
    vec![
        Beat::new(0.0).opacity(0.0),
        Beat::new(LEAVE).opacity(0.0),
        Beat::new(LEAVE + 0.3),
        Beat::new(ARRIVE)
            .translate(x, y)
            .easing(Easing::EASE_IN_OUT),
        Beat::new(ARRIVE + 0.3).opacity(0.0).translate(x, y),
    ]
});

static ARRIVAL: Beats = LazyLock::new(|| {
    vec![
        Beat::new(0.0).opacity(0.0),
        Beat::new(ARRIVE - 0.05).opacity(0.0),
        Beat::new(ARRIVE + 0.3),
    ]
});

const UNPLUGGED: f32 = 26.0;
static PLUG: Beats = LazyLock::new(|| {
    vec![
        Beat::new(0.0).translate(0.0, UNPLUGGED),
        Beat::new(0.8).translate(0.0, UNPLUGGED),
        Beat::new(1.8).easing(Easing::EASE_IN_OUT),
        Beat::new(3.8),
        Beat::new(4.8)
            .translate(0.0, UNPLUGGED)
            .easing(Easing::EASE_IN_OUT),
    ]
});

const PRESSED: f64 = 1.4;
const PERIOD: f64 = 4.8;

static TAP: Beats = LazyLock::new(|| {
    vec![
        Beat::new(0.0).opacity(0.0),
        Beat::new(0.8).opacity(0.0),
        Beat::new(1.2),
        Beat::new(PRESSED).scale(0.86),
        Beat::new(PRESSED + 0.2),
        Beat::new(PRESSED + 0.7).opacity(0.0),
        Beat::new(PERIOD).opacity(0.0),
    ]
});
static SWITCH_FILL: Beats = LazyLock::new(|| {
    vec![
        Beat::new(0.0).opacity(0.0),
        Beat::new(PRESSED).opacity(0.0),
        Beat::new(PRESSED + 0.25),
        Beat::new(PERIOD - 0.4),
        Beat::new(PERIOD).opacity(0.0),
    ]
});
static SWITCH_KNOB: Beats = LazyLock::new(|| {
    vec![
        Beat::new(0.0),
        Beat::new(PRESSED),
        Beat::new(PRESSED + 0.25).translate(14.0, 0.0),
        Beat::new(PERIOD - 0.4).translate(14.0, 0.0),
        Beat::new(PERIOD),
    ]
});
static AFTER_SWITCH: Beats = LazyLock::new(|| {
    vec![
        Beat::new(0.0).opacity(0.0),
        Beat::new(PRESSED + 0.7).opacity(0.0),
        Beat::new(PRESSED + 1.0),
        Beat::new(PERIOD - 0.4),
        Beat::new(PERIOD).opacity(0.0),
    ]
});

pub const TAPS: usize = 7;
const TAP_GAP: f64 = 0.42;
const TAPS_FROM: f64 = 0.8;
const TAPS_DONE: f64 = TAPS_FROM + TAP_GAP * TAPS as f64;
const TAPS_PERIOD: f64 = TAPS_DONE + 2.0;
static SEVEN_TAPS: Beats = LazyLock::new(|| {
    let mut beats = vec![Beat::new(0.0).opacity(0.0), Beat::new(TAPS_FROM)];
    for tap in 0..TAPS {
        let at = TAPS_FROM + TAP_GAP * tap as f64;
        beats.push(Beat::new(at + 0.16).scale(0.86));
        beats.push(Beat::new(at + TAP_GAP - 0.01));
    }
    beats.push(Beat::new(TAPS_DONE + 0.4).opacity(0.0));
    beats.push(Beat::new(TAPS_PERIOD).opacity(0.0));
    beats
});
static TAP_COUNT: LazyLock<Vec<Vec<Beat>>> = LazyLock::new(|| {
    (0..TAPS)
        .map(|tap| {
            let at = TAPS_FROM + TAP_GAP * tap as f64 + 0.12;
            vec![
                Beat::new(0.0).opacity(0.0),
                Beat::new(at).opacity(0.0),
                Beat::new(at + 0.16),
                Beat::new(TAPS_PERIOD - 0.4),
                Beat::new(TAPS_PERIOD).opacity(0.0),
            ]
        })
        .collect()
});

fn looped(beats: &'static Beats) -> Sequence {
    Sequence::new(beats).repeating()
}

pub fn to_phone() -> Sequence {
    Sequence::new(&TO_PHONE)
}
pub fn arrival() -> Sequence {
    Sequence::new(&ARRIVAL)
}
pub fn plug() -> Sequence {
    looped(&PLUG)
}
pub fn tap() -> Sequence {
    looped(&TAP)
}
pub fn switch_fill() -> Sequence {
    looped(&SWITCH_FILL)
}
pub fn switch_knob() -> Sequence {
    looped(&SWITCH_KNOB)
}
pub fn after_switch() -> Sequence {
    looped(&AFTER_SWITCH)
}
pub fn seven_taps() -> Sequence {
    looped(&SEVEN_TAPS)
}
pub fn tap_count(tap: usize) -> Sequence {
    Sequence::new(&TAP_COUNT[tap]).repeating()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_choreography_is_a_valid_sequence() {
        for sequence in [
            to_phone(),
            arrival(),
            plug(),
            tap(),
            switch_fill(),
            switch_knob(),
            after_switch(),
            seven_taps(),
        ] {
            assert!(sequence.duration() > 0.0);
        }
        for tap in 0..TAPS {
            assert_eq!(tap_count(tap).duration(), TAPS_PERIOD);
        }
    }
}
