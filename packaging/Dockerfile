FROM golang:1.27-bookworm AS cli
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
ARG VERSION
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X github.com/narasaka/universal-clipboard/internal/sync.Release=$VERSION" \
    -o /out/uclip ./cmd/uclip

FROM rust:1.99-bookworm AS rust

FROM ubuntu:22.04 AS app
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates gcc libc6-dev
COPY --from=rust /usr/local/cargo /usr/local/cargo
COPY --from=rust /usr/local/rustup /usr/local/rustup
ENV CARGO_HOME=/usr/local/cargo RUSTUP_HOME=/usr/local/rustup PATH=/usr/local/cargo/bin:$PATH
WORKDIR /src/gui
COPY gui .
ARG VERSION
RUN UCLIP_VERSION=$VERSION cargo build --release --locked --target-dir /target

FROM ubuntu:22.04 AS package
WORKDIR /release
COPY --from=cli /out/uclip .
COPY --from=app /target/release/uclip-gui .
COPY assets/icon.svg gui/uclip-gui.desktop.in ./
ARG VERSION
ARG TARGETARCH
RUN mkdir /out && tar --owner=0 --group=0 --numeric-owner -czf "/out/uclip-$VERSION-linux-$TARGETARCH.tar.gz" *

FROM scratch
COPY --from=package /out /
