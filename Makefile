.PHONY: build build-all build-gui demo-gui test test-gui test-iphone test-android android-server install install-gui package clean

BUILD_FLAGS := -trimpath -ldflags="-s -w"
DIST := dist
EXE := $(shell go env GOEXE)
BINDIR ?= $(HOME)/.local/bin
DATADIR ?= $(or $(XDG_DATA_HOME),$(HOME)/.local/share)

build:
	go build $(BUILD_FLAGS) -o "$(DIST)/uclip$(EXE)" ./cmd/uclip

build-all:
	@mkdir -p "$(DIST)"
	@set -e; for os in linux darwin windows; do \
		ext=; [ $$os != windows ] || ext=.exe; \
		for arch in amd64 arm64; do \
			GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build $(BUILD_FLAGS) \
				-o "$(DIST)/uclip-$$os-$$arch$$ext" ./cmd/uclip; \
		done; \
	done

build-gui: build
	cd gui && cargo build --release --locked --target-dir target
	install -m 755 gui/target/release/uclip-gui "$(DIST)/uclip-gui"

demo-gui:
	cd gui && cargo run --release --locked --target-dir target -- --demo

test:
	go test -v -race ./...

test-gui:
	cd gui && cargo test --locked --target-dir target

test-iphone:
	go test -race ./internal/iphone

test-android:
	go test -race ./internal/android

android-server:
	internal/android/server/build.sh

install:
	GOBIN="$(BINDIR)" go install $(BUILD_FLAGS) ./cmd/uclip
	"$(BINDIR)/uclip" setup $(SETUP_FLAGS)

install-gui: build-gui
	install -Dm 755 "$(DIST)/uclip" "$(BINDIR)/uclip"
	install -Dm 755 "$(DIST)/uclip-gui" "$(BINDIR)/uclip-gui"
	install -Dm 644 assets/icon.svg "$(DATADIR)/icons/hicolor/scalable/apps/uclip-gui.svg"
	mkdir -p "$(DATADIR)/applications"
	sed 's|@BINDIR@|$(BINDIR)|' gui/uclip-gui.desktop.in > "$(DATADIR)/applications/uclip-gui.desktop"

package:
	docker build --build-arg VERSION="$(VERSION)" --file packaging/Dockerfile --output "$(DIST)/release" .

clean:
	rm -rf "$(DIST)" gui/target
