---
type: How-to
title: "Run in Docker"
description: "Run xtools-mcp from its container image with the host's usbmuxd, add it to a compose stack and do the one-time setup of the SDK and the sign-in."
status: stable
tags: [how-to, docker]
sources:
  - id: dockerfile
    resource: "https://github.com/dateo/xtools-mcp/blob/main/Dockerfile"
    title: "The container image"
  - id: compose
    resource: "https://github.com/dateo/xtools-mcp/blob/main/compose.example.yaml"
    title: "The compose example"
timestamp: "2026-12-07T07:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-07T07:00:00Z }
---

# Run in Docker

The image `ghcr.io/dateo/xtools-mcp` (amd64 and arm64) contains
xtools-mcp, xtool, Swift 6.2 and libimobiledevice's tools.[^dockerfile]
The phone stays on the host: the container talks to the host's usbmuxd
through its socket.

## On the host

    sudo apt install usbmuxd

Attach the iPhone, unlock it, trust the computer and turn on Developer Mode.

## A compose service

Copy `compose.example.yaml` into your stack.[^compose] It mounts:

| Mount | Why |
| --- | --- |
| `/var/run/usbmuxd` | The phone, through the host's usbmuxd |
| The repositories, at the same path as on the host | So paths agree between the host, the agents and the server |
| `config.json` at `/etc/xtools-mcp/config.json` | The [configuration](../reference/configuration.md) |
| A volume at `/data` | xtool's sign-in, the iOS SDK and the build logs |

Set `user:` to the owner of the repositories (builds write `.build` and
`xtool/` there) and put a token in `XTOOLS_MCP_TOKEN`. The server
listens on port 8766. Keep it on the stack's network, or publish it on
loopback only.

## One-time setup

With the service named `xtools-mcp`:

1. The iOS SDK, from an Xcode `.xip` downloaded from developer.apple.com:

       docker compose run --rm -v ~/Downloads:/xip:ro --entrypoint xtool \
         xtools-mcp sdk install /xip/Xcode_26.xip

2. The [sign-in](sign-in.md), with an App Store Connect API key:

       docker compose run --rm -it -v ~/keys:/key:ro --entrypoint xtool \
         xtools-mcp auth login --mode key

   Give `/key/AuthKey_<id>.p8` as the key path. xtool keeps the key in
   `/data`; treat that volume like the key.
3. The first run of each project, to answer xtool's questions:

       docker compose run --rm -it -w /home/me/src/my-app --entrypoint xtool \
         xtools-mcp dev run

Then start the service and connect the agent as in
[Install on a host](install.md#4-connect-an-agent).

## Without compose

    docker run -d --name xtools-mcp --user "$(id -u):$(id -g)" \
      -e XTOOLS_MCP_TOKEN="$(cat ~/.config/xtools-mcp/token)" \
      -v /var/run/usbmuxd:/var/run/usbmuxd \
      -v "$HOME/src:$HOME/src" \
      -v "$PWD/config.json:/etc/xtools-mcp/config.json:ro" \
      -v xtools-data:/data -p 127.0.0.1:8766:8766 \
      ghcr.io/dateo/xtools-mcp:latest

# Citations

- `dockerfile`: [The container image](https://github.com/dateo/xtools-mcp/blob/main/Dockerfile)
- `compose`: [The compose example](https://github.com/dateo/xtools-mcp/blob/main/compose.example.yaml)

[^dockerfile]: The container image
[^compose]: The compose example
