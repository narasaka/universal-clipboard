use crate::cli::Build;
use crate::event::Event;
use crate::pairing::{Device, Link};
use crate::snapshot::{Daemon, Peer, Phone, Phones, Snapshot};

const HOST: &str = "this computer";
const NEXT_VERSION: &str = "v1.1.0";

pub struct Demo {
    queue: Vec<(f64, Event)>,
    world: Snapshot,
    developer_mode: bool,
    syncs: u32,
    phone_copy: Option<(f64, &'static str)>,
    pairing: Option<Pairing>,
    updated: bool,
}

struct Pairing {
    due: f64,
    run: u64,
    device: Device,
    link: Link,
}

impl Demo {
    pub fn new() -> Demo {
        let world = Snapshot {
            updates_itself: true,
            ..Snapshot::default()
        };
        Demo {
            queue: vec![
                (0.0, Event::Snapshot(world.clone())),
                (
                    0.0,
                    Event::CliChecked(Some(Build {
                        version: "v1.0.0".into(),
                        packaged: true,
                    })),
                ),
            ],
            world,
            developer_mode: false,
            syncs: 0,
            phone_copy: None,
            pairing: None,
            updated: false,
        }
    }

    pub fn without_cli() -> Demo {
        let mut demo = Demo::new();
        demo.queue = vec![(0.0, Event::CliChecked(None))];
        demo
    }

    pub fn already_paired() -> Demo {
        let mut demo = Demo::new();
        demo.install_service();
        demo.world.iphone = Some(Phone {
            wifi: true,
            enabled: true,
        });
        let daemon = demo.daemon();
        daemon.phones = Some(Phones {
            iphone: true,
            android: false,
        });
        daemon.sync_peers = Some(vec![Peer {
            host_name: "studio-mac".into(),
            address: "100.64.0.7:8377".into(),
            os: "macos".into(),
            reachable: true,
        }]);
        daemon.stats.sent_count = 12;
        daemon.stats.received_count = 7;
        demo.queue[0].1 = Event::Snapshot(demo.world.clone());
        demo
    }

    pub fn updated() -> Demo {
        let mut demo = Demo::already_paired();
        demo.at(0.0, Event::Updated);
        demo
    }

    fn install_service(&mut self) {
        if !self.world.installed {
            self.world.installed = true;
            self.world.starts_at_login = true;
        }
    }

    pub fn check_for_update(&mut self, now: f64) {
        let newer = (!self.updated).then(|| NEXT_VERSION.into());
        self.at(now + 1.2, Event::UpdateChecked(Ok(newer)));
    }

    pub fn install_update(&mut self, now: f64) {
        self.updated = true;
        self.at(now + 3.0, Event::Updated);
        self.at(now + 3.0, Event::UpdateFinished(Ok(())));
    }

    fn daemon(&mut self) -> &mut Daemon {
        self.world.daemon.get_or_insert_with(|| Daemon {
            device: HOST.into(),
            phones: Some(Phones::default()),
            ..Daemon::default()
        })
    }

    fn at(&mut self, due: f64, event: Event) {
        self.queue.push((due, event));
    }

    pub fn start_setup(&mut self, device: Device, link: Link, run: u64, now: f64) {
        self.cancel_setup();
        let mut line = |after: f64, text: &str| {
            self.queue.push((
                now + after,
                Event::SetupLine {
                    run,
                    line: text.into(),
                },
            ));
        };
        let finish = match device {
            Device::IPhone if !self.developer_mode => {
                line(4.5, "Tap Trust on the iPhone if prompted.");
                self.developer_mode = true;
                let result = Err("Developer Mode is off.".into());
                self.at(now + 9.0, Event::SetupFinished { run, result });
                return;
            }
            Device::IPhone => {
                line(1.2, "Tap Trust on the iPhone if prompted.");
                line(2.0, "Paired iPhone.");
                4.2
            }
            Device::Android => {
                line(
                    4.5,
                    "Unlock the phone and tap Allow on the USB debugging prompt.",
                );
                line(9.0, "Paired Android phone (API 36).");
                11.2
            }
            Device::Computer => 2.4,
        };
        self.pairing = Some(Pairing {
            due: now + finish,
            run,
            device,
            link,
        });
    }

    fn pair(&mut self, pairing: Pairing) {
        let Pairing {
            due,
            run,
            device,
            link,
        } = pairing;
        self.install_service();
        self.daemon();
        let phone = Phone {
            wifi: link == Link::Wifi,
            enabled: true,
        };
        match device {
            Device::IPhone => self.world.iphone = Some(phone),
            Device::Android => self.world.android = Some(phone),
            Device::Computer => {
                self.daemon().sync_peers = Some(vec![Peer {
                    host_name: "studio-mac".into(),
                    address: "100.64.0.7:8377".into(),
                    os: "macos".into(),
                    reachable: true,
                }]);
            }
        }
        self.at(due, Event::Snapshot(self.world.clone()));
        self.at(
            due,
            Event::SetupFinished {
                run,
                result: Ok(()),
            },
        );
        self.connect(device, true);
        self.at(due + 1.8, Event::Snapshot(self.world.clone()));
    }

    fn connect(&mut self, device: Device, on: bool) {
        let phones = self.daemon().phones.get_or_insert_default();
        match device {
            Device::IPhone => phones.iphone = on,
            Device::Android => phones.android = on,
            Device::Computer => {}
        }
    }

    pub fn cancel_setup(&mut self) {
        self.pairing = None;
        self.queue.retain(|(_, event)| {
            !matches!(event, Event::SetupLine { .. } | Event::SetupFinished { .. })
        });
    }

    pub fn expect_copy_from(&mut self, device: Device, now: f64) {
        self.phone_copy = device.origin().map(|origin| (now + 7.0, origin));
    }

    fn record_sync(&mut self, origin: &str, due: f64) {
        self.syncs += 1;
        let marker = format!("demo-{}", self.syncs);
        let stats = &mut self.daemon().stats;
        stats.last_sync_at = marker;
        stats.last_origin = origin.into();
        if origin == HOST {
            stats.sent_count += 1;
        } else {
            stats.received_count += 1;
        }
        self.at(due, Event::Snapshot(self.world.clone()));
    }

    pub fn run(&mut self, args: &[&str], now: f64) {
        if let ["copy", _] = args {
            self.record_sync(HOST, now + 0.2);
            self.at(now + 0.2, Event::Copied);
            return;
        }
        self.queue
            .retain(|(_, event)| !matches!(event, Event::Snapshot(_)));
        if args[0] == "stop" {
            self.phone_copy = None;
        }
        match args {
            ["stop"] => self.world.daemon = None,
            ["start"] => {
                let iphone = self
                    .world
                    .iphone
                    .as_ref()
                    .is_some_and(|phone| phone.enabled);
                let android = self
                    .world
                    .android
                    .as_ref()
                    .is_some_and(|phone| phone.enabled);
                self.daemon().phones = Some(Phones { iphone, android });
            }
            ["autostart", choice] => self.world.starts_at_login = *choice == "on",
            ["auto-upgrade", choice] => self.world.updates_itself = *choice == "on",
            [action, flag] => {
                let on = *action == "start";
                let (device, phone) = if *flag == "--iphone" {
                    (Device::IPhone, &mut self.world.iphone)
                } else {
                    (Device::Android, &mut self.world.android)
                };
                if let Some(phone) = phone {
                    phone.enabled = on;
                }
                self.connect(device, on);
            }
            _ => {}
        }
        self.at(now + 0.4, Event::Snapshot(self.world.clone()));
    }

    pub fn next_event(&mut self, now: f64) -> Option<Event> {
        if let Some((due, origin)) = self.phone_copy.filter(|(due, _)| *due <= now) {
            self.phone_copy = None;
            self.record_sync(origin, due);
        }
        if let Some(pairing) = self.pairing.take_if(|pairing| pairing.due <= now) {
            self.pair(pairing);
        }
        let (index, _) = self
            .queue
            .iter()
            .enumerate()
            .filter(|(_, (due, _))| *due <= now)
            .min_by(|(_, a), (_, b)| a.0.total_cmp(&b.0))?;
        Some(self.queue.remove(index).1)
    }

    pub fn next_due(&self) -> Option<f64> {
        self.queue
            .iter()
            .map(|(due, _)| *due)
            .chain(self.phone_copy.map(|(due, _)| due))
            .chain(self.pairing.as_ref().map(|pairing| pairing.due))
            .min_by(f64::total_cmp)
    }
}
