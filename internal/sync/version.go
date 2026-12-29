package sync

import "runtime/debug"

var Release string

// Version is shared by the CLI, daemon and relay. A versioned go install
// supplies the published module version. Local builds can otherwise report
// the previous tag or a VCS pseudo-version while preparing a release.
var Version = func() string {
	const release = "v0.4.0"
	if Release != "" {
		return Release
	}
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return release
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs" {
			return release
		}
	}
	return info.Main.Version
}()
