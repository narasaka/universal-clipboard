module github.com/narasaka/universal-clipboard

go 1.26.0

require (
	github.com/danielpaulus/go-ios v1.3.2
	github.com/godbus/dbus/v5 v5.1.0
	github.com/google/uuid v1.1.2
	github.com/grandcat/zeroconf v1.0.0
	github.com/jezek/xgb v1.3.1
	github.com/urfave/cli/v3 v3.15.0
	golang.design/x/clipboard v0.11.0
	golang.design/x/x11 v0.2.0
	golang.org/x/mod v0.35.0
	golang.org/x/net v0.55.0
	golang.org/x/sys v0.45.0
	golang.org/x/term v0.43.0
	gvisor.dev/gvisor v0.0.0-20240405191320-0878b34101b5
	howett.net/plist v1.0.1
)

require (
	github.com/Masterminds/semver v1.5.0 // indirect
	github.com/cenkalti/backoff v2.2.1+incompatible // indirect
	github.com/ebitengine/purego v0.10.1 // indirect
	github.com/google/btree v1.1.2 // indirect
	github.com/miekg/dns v1.1.57 // indirect
	go.mozilla.org/pkcs7 v0.9.0 // indirect
	golang.org/x/crypto v0.52.0 // indirect
	golang.org/x/exp/shiny v0.0.0-20250606033433-dcc06ee1d476 // indirect
	golang.org/x/image v0.28.0 // indirect
	golang.org/x/mobile v0.0.0-20250606033058-a2a15c67f36f // indirect
	golang.org/x/sync v0.20.0 // indirect
	golang.org/x/text v0.37.0 // indirect
	golang.org/x/time v0.5.0 // indirect
	golang.org/x/tools v0.44.0 // indirect
	software.sslmate.com/src/go-pkcs12 v0.7.2 // indirect
)

// Keep the accidental v0.2.0 and retraction-only v0.2.1 out of Go version selection.
retract [v0.2.0, v0.2.1]
