---
type: How-to
title: "Install on a host"
description: "Install xtools-mcp next to xtool on a Linux machine with an iPhone attached, configure a project and connect an agent."
status: stable
tags: [how-to, install]
sources:
  - id: main
    resource: "https://github.com/dateo/xtools-mcp/blob/main/main.go"
    title: "Flags and transports"
  - id: service
    resource: "https://github.com/dateo/xtools-mcp/blob/main/contrib/xtools-mcp.service"
    title: "The systemd user service"
timestamp: "2026-12-07T07:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-07T07:00:00Z }
---

# Install on a host

For the container instead, see [Run in Docker](docker.md).

## 1. Prepare the host and the phone

1. Install usbmuxd and libimobiledevice's tools:

       sudo apt install usbmuxd libimobiledevice-utils ideviceinstaller

2. Install [xtool](https://xtool.sh/documentation/xtooldocs/installation-linux)
   and set it up: `xtool setup`, or `xtool sdk install <Xcode.xip>` and
   [sign in](sign-in.md).
3. Attach the iPhone by USB, unlock it and trust the computer. Turn on
   **Developer Mode** (Settings › Privacy & Security): launching apps needs it.
4. In each project, run `xtool dev run` once by hand, to answer xtool's
   first questions (team, certificates).

## 2. Install xtools-mcp

Download the binary from the
[releases](https://github.com/dateo/xtools-mcp/releases), or build it with
Go 1.24 or newer:

    go install github.com/dateo/xtools-mcp@latest

## 3. Configure the projects

    mkdir -p ~/.config/xtools-mcp
    cat > ~/.config/xtools-mcp/config.json <<'JSON'
    { "projects": { "my-app": { "path": "/home/me/src/my-app" } } }
    JSON

The bundle ID and the process name come from the project's `xtool.yml`.
All options are in [Configuration](../reference/configuration.md).

## 4. Connect an agent

**On the same machine**, over stdio:

    claude mcp add xtools -- xtools-mcp

**From a container or another machine**, over HTTP with a token.[^main]
Run it as the user service in `contrib/`:[^service]

    openssl rand -hex 32 > ~/.config/xtools-mcp/token
    chmod 600 ~/.config/xtools-mcp/token
    cp contrib/xtools-mcp.service ~/.config/systemd/user/
    systemctl --user enable --now xtools-mcp

    claude mcp add --transport http xtools http://<host>:8766/mcp \
      --header "Authorization: Bearer $(cat ~/.config/xtools-mcp/token)"

Bind the port so that only your agents can reach it: the token lets its
holder install and start the configured apps on your phone.

Builds take minutes. The server sends progress every 10 seconds to clients
that ask for it; if your client still gives up, raise its tool timeout
(Claude Code: `MCP_TOOL_TIMEOUT` in milliseconds).

## 5. Check it

Ask the agent to call `status`. It lists the projects, the phone, and
whether the SDK is installed and xtool is signed in.

# Citations

- `main`: [Flags and transports](https://github.com/dateo/xtools-mcp/blob/main/main.go)
- `service`: [The systemd user service](https://github.com/dateo/xtools-mcp/blob/main/contrib/xtools-mcp.service)

[^main]: Flags and transports
[^service]: The systemd user service
