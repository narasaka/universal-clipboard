use std::fs;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Device {
    IPhone,
    Android,
    Computer,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Link {
    Wifi,
    Usb,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Stage {
    Plug,
    Unlock,
    Trust,
    DeveloperMode,
    AllowDebugging,
    Start,
}

const MARKERS: &[(&str, Stage)] = &[
    ("Tap Trust on the iPhone", Stage::Trust),
    ("Unlock the iPhone to continue", Stage::Unlock),
    ("Paired iPhone.", Stage::Start),
    ("Unlock the phone and tap Allow", Stage::AllowDebugging),
    ("Paired Android phone", Stage::Start),
];

const DEVELOPER_MODE_ERROR: &str = "Developer Mode is off";

impl Device {
    pub fn name(self) -> &'static str {
        match self {
            Device::IPhone => "iPhone",
            Device::Android => "Android phone",
            Device::Computer => "computer",
        }
    }

    pub fn is_phone(self) -> bool {
        self != Device::Computer
    }

    pub fn first_stage(self) -> Stage {
        if self.is_phone() {
            Stage::Plug
        } else {
            Stage::Start
        }
    }

    pub fn setup_args(self, link: Link) -> Vec<&'static str> {
        let mut args = vec!["setup"];
        match self {
            Device::IPhone => args.push("--iphone"),
            Device::Android => args.push("--android"),
            Device::Computer => return args,
        }
        if link == Link::Wifi {
            args.push("--wifi");
        }
        args
    }

    pub fn origin(self) -> Option<&'static str> {
        match self {
            Device::IPhone => Some("iPhone (CoreDevice)"),
            Device::Android => Some("Android (ADB)"),
            Device::Computer => None,
        }
    }
}

pub fn stage_for_line(line: &str) -> Option<Stage> {
    MARKERS
        .iter()
        .find(|(marker, _)| line.contains(marker))
        .map(|(_, stage)| *stage)
}

pub fn needs_developer_mode(error: &str) -> bool {
    error.contains(DEVELOPER_MODE_ERROR)
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Failure {
    pub message: String,
    pub fix: Option<Fix>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Fix {
    pub hint: &'static str,
    pub command: Option<String>,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Distro {
    Arch,
    Debian,
    Fedora,
    Other,
}

impl Distro {
    pub fn detect() -> Distro {
        Distro::parse(&fs::read_to_string("/etc/os-release").unwrap_or_default())
    }

    fn parse(os_release: &str) -> Distro {
        let ids: Vec<&str> = os_release
            .lines()
            .filter_map(|line| {
                line.strip_prefix("ID=")
                    .or_else(|| line.strip_prefix("ID_LIKE="))
            })
            .flat_map(|value| value.trim_matches('"').split_whitespace())
            .collect();
        let is = |names: &[&str]| ids.iter().any(|id| names.contains(id));
        if is(&["arch"]) {
            Distro::Arch
        } else if is(&["debian", "ubuntu"]) {
            Distro::Debian
        } else if is(&["fedora"]) {
            Distro::Fedora
        } else {
            Distro::Other
        }
    }
}

const UDEV_RULE: &str = r#"echo 'SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ENV{ID_USB_INTERFACES}=="*:ff4201:*", TAG+="uaccess"' | sudo tee /etc/udev/rules.d/70-uclip-android.rules && sudo udevadm control --reload-rules && sudo udevadm trigger --subsystem-match=usb"#;

pub fn explain(error: &str, distro: Distro) -> Failure {
    let mut message = error.to_owned();
    if let Some(first) = message.get(..1) {
        message.replace_range(..1, &first.to_uppercase());
    }
    if !message.ends_with('.') {
        message.push('.');
    }
    let fix = if error.contains("usbmuxd") {
        Some(Fix {
            hint: "UClip talks to iPhones through usbmuxd. Install it, reconnect the phone and try again.",
            command: match distro {
                Distro::Arch => Some("sudo pacman -S --needed usbmuxd".into()),
                Distro::Debian => Some("sudo apt install -y usbmuxd".into()),
                Distro::Fedora => Some("sudo dnf install usbmuxd".into()),
                Distro::Other => None,
            },
        })
    } else if error.contains("udev rules") {
        Some(Fix {
            hint: "Linux needs a rule that lets you use this phone over USB. Add it, then unplug and reconnect the phone.",
            command: Some(match distro {
                Distro::Arch => "sudo pacman -S --needed android-udev".into(),
                _ => UDEV_RULE.into(),
            }),
        })
    } else {
        None
    };
    Failure { message, fix }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_marker_is_still_printed_by_the_cli() {
        let sources = [
            include_str!("../../internal/iphone/device.go"),
            include_str!("../../internal/android/device.go"),
            include_str!("../../internal/iphone/bridge.go"),
            include_str!("../../internal/android/bridge.go"),
            include_str!("../../cmd/uclip/phone.go"),
        ]
        .concat();
        for marker in MARKERS
            .iter()
            .map(|(text, _)| *text)
            .chain([DEVELOPER_MODE_ERROR])
            .chain([Device::IPhone, Device::Android].map(|device| device.origin().unwrap()))
        {
            assert!(
                sources.contains(marker),
                "the CLI no longer prints {marker:?}"
            );
        }
    }

    #[test]
    fn ubuntu_and_omarchy_get_their_own_package_manager() {
        let error = "no iPhone detected. Check the USB data cable and usbmuxd, then try again";
        let command = |os_release| {
            explain(error, Distro::parse(os_release))
                .fix
                .unwrap()
                .command
                .unwrap()
        };
        assert!(command("ID=omarchy\nID_LIKE=arch\n").contains("pacman"));
        assert!(command("NAME=Ubuntu\nID=ubuntu\nID_LIKE=debian\n").contains("apt"));
    }
}
