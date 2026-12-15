# xtools-mcp with xtool, a Swift toolchain and libimobiledevice's tools.
# The iPhone stays on the host: mount the host's usbmuxd socket. See README.

FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY internal/ internal/
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /xtools-mcp .
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /stripsplit ./cmd/stripsplit

# xtool 1.24 builds with Swift 6.4 and the Darwin SDK made from Xcode 27.1.
FROM swift:6.4-noble
LABEL org.opencontainers.image.title="xtools-mcp" \
      org.opencontainers.image.description="MCP server that builds and runs xtool iOS projects on the iPhone attached to the host" \
      org.opencontainers.image.source="https://github.com/dateo/xtools-mcp" \
      org.opencontainers.image.licenses="Apache-2.0"
ARG XTOOL_VERSION=1.24.0
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl squashfs-tools libimobiledevice-utils ideviceinstaller zip unzip make patch rsync \
      tesseract-ocr tesseract-ocr-eng tesseract-ocr-deu llvm-18 \
 && rm -rf /var/lib/apt/lists/*
# Apple Root CA, which Linux CA bundles leave out: go-ios asks
# gs.apple.com (signed by it) to personalize the developer disk image.
# SHA-256 B0:B1:73:0E:CB:C7:FF:45:05:14:2C:49:F1:29:5E:6E:DA:6B:CA:ED:7E:2C:68:C5:BE:91:B5:A1:10:01:F0:24
COPY certs/apple-root-ca.crt /usr/local/share/ca-certificates/apple-root-ca.crt
RUN set -eux; \
    test "$(openssl x509 -in /usr/local/share/ca-certificates/apple-root-ca.crt -noout -fingerprint -sha256)" = \
      "sha256 Fingerprint=B0:B1:73:0E:CB:C7:FF:45:05:14:2C:49:F1:29:5E:6E:DA:6B:CA:ED:7E:2C:68:C5:BE:91:B5:A1:10:01:F0:24"; \
    update-ca-certificates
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
# find and tap_text read the screen with tesseract; crashes names the app's
# frames with llvm-18's dsymutil and llvm-symbolizer (versioned names only,
# so the Swift toolchain's own llvm tools keep /usr/bin) and swift-demangle.
RUN for t in tesseract swift-demangle /usr/lib/llvm-18/bin/dsymutil /usr/lib/llvm-18/bin/llvm-symbolizer; do \
      command -v "$t" >/dev/null || { echo "missing: $t" >&2; exit 1; }; done
# Go and rcodesign: a project's pre_build may build Go code for iOS (cgo
# with the SDK's clang), and appstore_upload signs for distribution.
COPY --from=build /usr/local/go /usr/local/go
ENV PATH=$PATH:/usr/local/go/bin
ARG RCODESIGN_VERSION=0.29.0
ARG RCODESIGN_SHA256_x86_64=dbe85cedd8ee4217b64e9a0e4c2aef92ab8bcaaa41f20bde99781ff02e600002
ARG RCODESIGN_SHA256_aarch64=4af92c87ddf52f5f2d1258a3b4e56c7dcb8f1b2468df744976c5f139e031961f
RUN set -eux; arch="$(uname -m)"; \
    case "$arch" in \
      x86_64) sum="${RCODESIGN_SHA256_x86_64}" ;; \
      aarch64) sum="${RCODESIGN_SHA256_aarch64}" ;; \
      *) echo "rcodesign: no pinned checksum for $arch" >&2; exit 1 ;; \
    esac; \
    n="apple-codesign-${RCODESIGN_VERSION}-${arch}-unknown-linux-musl"; \
    curl -fsSL -o /tmp/rcodesign.tgz "https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign%2F${RCODESIGN_VERSION}/${n}.tar.gz"; \
    echo "${sum}  /tmp/rcodesign.tgz" | sha256sum -c -; \
    tar -xzf /tmp/rcodesign.tgz -C /tmp; install -m 0755 "/tmp/${n}/rcodesign" /usr/local/bin/rcodesign; \
    install -D -m 0644 "/tmp/${n}/COPYING" /usr/share/doc/rcodesign/COPYING; rm -rf /tmp/rcodesign.tgz "/tmp/${n}"; \
    rcodesign --version; go version
COPY --from=build /xtools-mcp /usr/local/bin/xtools-mcp
# In front of /usr/bin/llvm-objcopy: splits the strip -x -T that xtool
# emulates with it and that breaks app extensions (cmd/stripsplit).
# TODO: drop with xtool 2.0.0-beta.3 (xtool-org/xtool#497).
COPY --from=build /stripsplit /usr/local/bin/llvm-objcopy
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
