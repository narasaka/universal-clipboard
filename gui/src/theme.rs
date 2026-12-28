use rune::tok::TextStyle;
use rune::{Color, Spring};

pub const HEADLINE: TextStyle = TextStyle::new(28.0, 600.0).lh(35.0).tracking(-0.5);
pub const TITLE: TextStyle = TextStyle::new(18.0, 600.0).lh(24.0).tracking(-0.2);
pub const BODY: TextStyle = TextStyle::new(14.5, 400.0).lh(22.0);
pub const STRONG: TextStyle = TextStyle::new(14.5, 600.0).lh(20.0);
pub const SMALL: TextStyle = TextStyle::new(13.0, 400.0).lh(19.0);
pub const LABEL: TextStyle = TextStyle::new(13.5, 550.0).lh(18.0);
pub const CODE: TextStyle = TextStyle::new(12.5, 400.0).lh(18.0).mono();

pub const TRAVEL: Spring = Spring::new(0.7, 0.0);
pub const SETTLE: Spring = Spring::new(0.35, 0.0);

#[derive(Clone, Copy)]
pub struct Palette {
    pub paper: Color,
    pub panel: Color,
    pub raised: Color,
    pub rule: Color,
    pub ink: Color,
    pub muted: Color,
    pub faint: Color,
    pub signal: Color,
    pub blue: Color,
    pub danger: Color,
    pub shell: Color,
    pub screen: Color,
}

impl Palette {
    pub fn new(dark: bool) -> Palette {
        let blue = Color::srgb(0x338aff);
        if dark {
            Palette {
                paper: Color::srgb(0x0d0d0d),
                panel: Color::srgb(0x161616),
                raised: Color::srgb(0x1f1f1f),
                rule: Color::srgb(0x2e2e2e),
                ink: Color::srgb(0xf2f2f2),
                muted: Color::srgb(0xa0a0a0),
                faint: Color::srgb(0x6e6e6e),
                signal: Color::srgb(0x8ce7b3),
                blue,
                danger: Color::srgb(0xff8f7a),
                shell: Color::srgb(0x3a3a3c),
                screen: Color::srgb(0x202022),
            }
        } else {
            Palette {
                paper: Color::srgb(0xfcfcfa),
                panel: Color::srgb(0xf0f0ec),
                raised: Color::srgb(0xffffff),
                rule: Color::srgb(0xdededb),
                ink: Color::srgb(0x191919),
                muted: Color::srgb(0x5e5e5e),
                faint: Color::srgb(0x8c8c88),
                signal: Color::srgb(0x007647),
                blue,
                danger: Color::srgb(0xb3321b),
                shell: Color::srgb(0xc9c9c6),
                screen: Color::srgb(0xffffff),
            }
        }
    }
}
