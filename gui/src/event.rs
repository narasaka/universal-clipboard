use crate::snapshot::Snapshot;

#[derive(Clone, Debug)]
pub enum Event {
    CliChecked {
        found: bool,
    },
    Snapshot(Snapshot),
    SetupLine {
        run: u64,
        line: String,
    },
    SetupFinished {
        run: u64,
        result: Result<(), String>,
    },
    Copied,
    Updated,
    ActionFailed(String),
}
