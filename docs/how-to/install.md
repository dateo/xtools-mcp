---
type: How-to
title: "Install on a host"
description: "Set up a Linux machine with Swift, xtool, usbmuxd and an attached iPhone, install xtools-mcp, configure a project, connect an agent and check every step on the way."
status: stable
tags: [how-to, install]
sources:
  - id: main
    resource: "https://github.com/dateo/xtools-mcp/blob/main/main.go"
    title: "Flags and transports"
  - id: config
    resource: "https://github.com/dateo/xtools-mcp/blob/main/config.go"
    title: "The config file"
  - id: service
    resource: "https://github.com/dateo/xtools-mcp/blob/main/contrib/xtools-mcp.service"
    title: "The systemd user service"
timestamp: "2026-12-10T14:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T14:00:00Z }
---

# Install on a host

This guide sets up xtools-mcp directly on the Linux machine the iPhone is
plugged into. It takes about an hour, most of it downloading Xcode and
building the iOS SDK. To run it in a container instead, follow
[Run in Docker](docker.md); the steps for the phone and the Apple account
are the same.

Each step ends with a check. Do not go on until the check passes.

## What you need

- A Linux machine (x86_64 or arm64) with about 40 GB of free disk space
  for Xcode and the SDK, and `sudo` rights to install packages.
- An iPhone and a USB cable that carries data.
- An Apple ID. A paid [Apple Developer Program](https://developer.apple.com/programs/)
  membership is recommended: it lets xtool sign in with an API key and
  sign apps that need capabilities such as push or network extensions.
- An MCP client for the agent, for example Claude Code.

The commands below are for Debian and Ubuntu; other distributions have the
same packages under similar names.

## Step 1: Install Swift

xtool compiles with the Swift toolchain for Linux. xtool 1.24 expects
**Swift 6.4**.

1. Install it with [swiftly](https://www.swift.org/install/linux/), the
   official installer:

       curl -O https://download.swift.org/swiftly/linux/swiftly-$(uname -m).tar.gz
       tar zxf swiftly-$(uname -m).tar.gz
       ./swiftly init --quiet-shell-followup
       . ~/.local/share/swiftly/env.sh
       swiftly install 6.4 --use

2. Make sure every new shell finds it: `swiftly init` adds
   `. ~/.local/share/swiftly/env.sh` to your shell profile. A systemd
   service does not read that profile; [step 7](#step-7-run-the-server-as-a-service)
   handles that.

**Check:**

    swift --version
    # Swift version 6.4 (swift-6.4-RELEASE)

## Step 2: Install usbmuxd and libimobiledevice

usbmuxd owns the USB connection to the phone. The libimobiledevice tools
read the device log (`idevicesyslog`) and list installed apps
(`ideviceinstaller`); xtools-mcp uses both.

    sudo apt-get install usbmuxd libimobiledevice-utils ideviceinstaller zip unzip

usbmuxd starts by itself when a phone is plugged in (through udev).

Optional, for the tools that read the screen and crash reports: tesseract
for `find` and `tap_text`, and LLVM for file and line in `crashes`
(`swift-demangle` comes with Swift):

    sudo apt-get install tesseract-ocr tesseract-ocr-eng tesseract-ocr-deu llvm-18

**Check:**

    usbmuxd --version
    command -v idevicesyslog ideviceinstaller
    command -v tesseract /usr/lib/llvm-18/bin/llvm-symbolizer   # if you installed them

## Step 3: Connect and trust the iPhone

1. Unlock the iPhone and plug it in.
2. The phone asks **Trust This Computer?** Tap **Trust** and enter the
   passcode. If it does not ask, run `idevicepair pair` and look at the
   phone again.
3. Keep the phone unlocked during the first steps; a locked phone refuses
   new pairings.

**Check:**

    idevicepair validate
    # SUCCESS: Validated pairing with device 00008110-…
    ideviceinfo -k ProductVersion
    # 26.1

If `idevicepair` says *No device found*, try another cable or port, and
check `systemctl status usbmuxd`.

## Step 4: Install xtool

1. Download the AppImage for your architecture, make it executable and put
   it on the PATH:

       curl -fL "https://github.com/xtool-org/xtool/releases/latest/download/xtool-$(uname -m).AppImage" -o xtool
       chmod +x xtool
       sudo mv xtool /usr/local/bin/

   An AppImage needs FUSE 2 (`sudo apt-get install libfuse2`, on Ubuntu
   24.04 `libfuse2t64`). Without FUSE, unpack it instead:
   `./xtool --appimage-extract` and link `squashfs-root/AppRun` as
   `/usr/local/bin/xtool`.

**Check:**

    xtool --help
    # OVERVIEW: Cross-platform Xcode replacement

## Step 5: Download Xcode and set up xtool

xtool builds the iOS SDK from Apple's Xcode. xtool 1.24 expects
**Xcode 27.1**.

1. In a browser, open
   [developer.apple.com/download/all](https://developer.apple.com/download/all/?q=Xcode),
   sign in with your Apple ID and download **Xcode 27.1** as a `.xip`
   file (about 3 GB). The page needs a browser sign-in; `curl` does not
   work.
2. Get your Apple sign-in ready: for a paid membership create an App Store
   Connect API key, otherwise use your Apple ID. Both are described in
   [Sign in to Apple](sign-in.md).
3. Run the setup:

       xtool setup

   It asks for the login mode and the credentials, then for the path to the
   `.xip` file. Building the SDK takes 10 to 30 minutes.

**Check:**

    xtool auth status
    # Logged in.
    swift sdk list
    # darwin

## Step 6: Install xtools-mcp and configure your project

1. Install the binary, either from the
   [releases](https://github.com/dateo/xtools-mcp/releases):

       arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
       curl -fLO "https://github.com/dateo/xtools-mcp/releases/latest/download/xtools-mcp-linux-$arch"
       curl -fLO https://github.com/dateo/xtools-mcp/releases/latest/download/SHA256SUMS
       sha256sum --check --ignore-missing SHA256SUMS
       install -m 755 "xtools-mcp-linux-$arch" ~/.local/bin/xtools-mcp

   or with Go 1.24 or newer: `go install github.com/dateo/xtools-mcp@latest`
   (it lands in `~/go/bin`).

2. Write the configuration. Each project is a folder with an `xtool.yml`;
   the name you give it is what the agent uses:[^config]

       mkdir -p ~/.config/xtools-mcp
       cat > ~/.config/xtools-mcp/config.json <<'JSON'
       {
         "projects": {
           "my-app": { "path": "/home/me/src/my-app" }
         }
       }
       JSON

   The bundle ID and the process name come from `bundleID` and `product`
   in the project's `xtool.yml`. Further options are in
   [Configuration](../reference/configuration.md).

3. Build and install the project **once by hand**. The first run asks
   questions an agent cannot answer, such as revoking an old certificate:

       cd /home/me/src/my-app
       xtool dev run

**Check:**

    xtools-mcp --version
    # 0.1.0

and the app is on the phone's home screen. If xtools-mcp refuses to start,
its message names the project and the problem (no `xtool.yml`, no bundle
ID, a relative path).

## Step 7: Run the server as a service

Skip this step if the agent runs on the same machine: it can start the
server itself over stdio (step 8).

For an agent in a container or on another machine, run the server over
HTTP with a token:[^main]

1. Create the token:

       openssl rand -hex 32 > ~/.config/xtools-mcp/token
       chmod 600 ~/.config/xtools-mcp/token

2. Install the user service from `contrib/`:[^service]

       mkdir -p ~/.config/systemd/user
       curl -fL https://raw.githubusercontent.com/dateo/xtools-mcp/main/contrib/xtools-mcp.service \
         -o ~/.config/systemd/user/xtools-mcp.service

   The service runs as you, so xtool finds your sign-in and SDK. It
   listens on `0.0.0.0:8766`; change `--listen` to the one address your
   agents use (for example a Docker bridge address) if you can.

3. Give the service your PATH, so it finds `swift` and `xtool`:

       systemctl --user edit xtools-mcp

   and add:

       [Service]
       Environment=PATH=%h/.local/share/swiftly/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin

4. Start it, and keep it running while you are logged out:

       systemctl --user daemon-reload
       systemctl --user enable --now xtools-mcp
       sudo loginctl enable-linger "$USER"

5. Allow the port only from where your agents run, for example with ufw:

       sudo ufw allow from 172.16.0.0/12 to any port 8766 proto tcp

**Check:**

    systemctl --user status xtools-mcp
    # Active: active (running)
    curl -s http://127.0.0.1:8766/healthz
    # ok
    curl -s -o /dev/null -w '%{http_code}\n' -X POST http://127.0.0.1:8766/mcp
    # 401

## Step 8: Connect the agent

**Claude Code on the same machine (stdio):**

    claude mcp add --scope user xtools -- ~/.local/bin/xtools-mcp

**Claude Code elsewhere (HTTP):** give it the address it can reach the
host at and the token:

    claude mcp add --scope user --transport http xtools http://<host>:8766/mcp \
      --header "Authorization: Bearer <token>"

Builds take minutes. Claude Code waits for a tool as long as
`MCP_TOOL_TIMEOUT` allows (in milliseconds); for long builds set, for
example, `MCP_TOOL_TIMEOUT=2700000` (45 minutes) in its environment.

**Check:** in Claude Code, `/mcp` lists **xtools** as connected. Then
ask:

> Call the xtools status tool.

The answer lists `my-app`, your iPhone, `darwin` in the SDK status and
*Signed in to Apple Developer Services: true*.

## Step 9: First session

Ask the agent, for example:

> Build my-app with xtools and fix the compiler errors.

> Run my-app on the phone, then read its logs for 20 seconds.

- `build` compiles without the phone; `run` builds, signs, installs and
  launches.
- `logs` reads only the app's own process. With `launch: true` it opens
  the log first and then starts the app, so the start-up messages are
  included.
- Launching needs **Developer Mode** (Settings › Privacy & Security ›
  Developer Mode, then restart). The switch appears after the first
  development install. If launching still fails, start the app on the
  phone and read the logs: xtool cannot mount the developer disk image
  that newer iOS versions need for launching from a computer.

## Updating and removing

- **xtools-mcp:** install the new binary and run
  `systemctl --user restart xtools-mcp`.
- **xtool:** replace `/usr/local/bin/xtool`. A new xtool may need a newer
  Xcode: run `xtool sdk install <new Xcode.xip>`.
- **Remove:** `systemctl --user disable --now xtools-mcp`, delete
  `~/.local/bin/xtools-mcp`, `~/.config/xtools-mcp` and
  `~/.local/state/xtools-mcp`, and `claude mcp remove xtools`.

If something fails, see [Troubleshooting](../troubleshooting.md).

# Citations

- `main`: [Flags and transports](https://github.com/dateo/xtools-mcp/blob/main/main.go)
- `config`: [The config file](https://github.com/dateo/xtools-mcp/blob/main/config.go)
- `service`: [The systemd user service](https://github.com/dateo/xtools-mcp/blob/main/contrib/xtools-mcp.service)

[^main]: Flags and transports
[^config]: The config file
[^service]: The systemd user service
