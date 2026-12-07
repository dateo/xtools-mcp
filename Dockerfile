# xtools-mcp with xtool, a Swift toolchain and libimobiledevice's tools.
# The iPhone stays on the host: mount the host's usbmuxd socket. See README.

FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /xtools-mcp .

# xtool 1.24 builds with Swift 6.4 and the Darwin SDK made from Xcode 27.1.
FROM swift:6.4-noble
LABEL org.opencontainers.image.title="xtools-mcp" \
      org.opencontainers.image.description="MCP server that builds and runs xtool iOS projects on the iPhone attached to the host" \
      org.opencontainers.image.source="https://github.com/dateo/xtools-mcp" \
      org.opencontainers.image.licenses="Apache-2.0"
ARG XTOOL_VERSION=1.24.0
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl squashfs-tools libimobiledevice-utils ideviceinstaller zip unzip \
 && rm -rf /var/lib/apt/lists/*
# The AppImage's file system unpacked without running the AppImage: no
# FUSE, and it works under emulation (multi-arch builds) too. The squashfs
# starts where the ELF runtime ends: e_shoff + e_shentsize * e_shnum.
RUN set -eux; arch="$(uname -m)"; f=/tmp/xtool.AppImage; \
    curl -fsSL -o "$f" "https://github.com/xtool-org/xtool/releases/download/${XTOOL_VERSION}/xtool-${arch}.AppImage"; \
    shoff=$(od -An -j40 -N8 -tu8 "$f" | tr -d ' '); \
    shentsize=$(od -An -j58 -N2 -tu2 "$f" | tr -d ' '); \
    shnum=$(od -An -j60 -N2 -tu2 "$f" | tr -d ' '); \
    unsquashfs -q -n -o $((shoff + shentsize * shnum)) -d /opt/xtool "$f"; \
    rm "$f"; chmod -R a+rX /opt/xtool; \
    ln -s /opt/xtool/AppRun /usr/local/bin/xtool; xtool --help >/dev/null
# The programs xtool runs (Sources: .name("…")): a missing one fails the
# build here, not a packaging step on the user's machine.
RUN for t in swift zip unzip tar cp chmod idevicesyslog ideviceinstaller; do \
      command -v "$t" >/dev/null || { echo "missing: $t" >&2; exit 1; }; done
COPY --from=build /xtools-mcp /usr/local/bin/xtools-mcp
COPY LICENSE /usr/share/doc/xtools-mcp/LICENSE

# Everything that must survive the container: xtool's sign-in
# (~/.config/xtool), the iOS SDK (~/.swiftpm/swift-sdks), build logs.
# Writable for any uid, so the container can run as the owner of the
# mounted repositories.
# Swift's Foundation (xtool, SwiftPM) takes the home folder from
# CFFIXED_USER_HOME first, then from the user database, and only then from
# HOME: uid 1000 is "ubuntu" (/home/ubuntu) in this image, so without it the
# sign-in and the SDK land outside the volume and are lost.
ENV HOME=/data \
    CFFIXED_USER_HOME=/data \
    XTOOLS_MCP_CONFIG=/etc/xtools-mcp/config.json \
    XTOOLS_MCP_LISTEN=0.0.0.0:8766
RUN mkdir -p /data /etc/xtools-mcp && chmod 1777 /data
VOLUME /data
EXPOSE 8766
ENTRYPOINT ["xtools-mcp"]
