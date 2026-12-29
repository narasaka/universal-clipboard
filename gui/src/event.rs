use crate::cli::Build;
use crate::snapshot::Snapshot;

#[derive(Clone, Debug)]
pub enum Event {
    CliChecked(Option<Build>),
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
    UpdateChecked(Result<Option<String>, String>),
    UpdateFinished(Result<(), String>),
    ActionFailed(String),
}
