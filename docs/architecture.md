---
type: Architecture
title: "Architecture"
description: "How an agent's tool call becomes an xtool or libimobiledevice command on the host, and which boundaries keep the Apple account and the phone there."
status: stable
tags: [architecture, security]
sources:
  - id: tools
    resource: "https://github.com/dateo/xtools-mcp/blob/main/tools.go"
    title: "The MCP tools"
  - id: run
    resource: "https://github.com/dateo/xtools-mcp/blob/main/run.go"
    title: "Running commands"
  - id: main
    resource: "https://github.com/dateo/xtools-mcp/blob/main/main.go"
    title: "Transports and the token"
  - id: dockerfile
    resource: "https://github.com/dateo/xtools-mcp/blob/main/Dockerfile"
    title: "The container image"
timestamp: "2026-12-10T14:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T14:00:00Z }
---

# Architecture

```mermaid
flowchart LR
  agent["AI agent<br/>(MCP client)"] -- "stdio, or HTTP + bearer token" --> mcp["xtools-mcp"]
  subgraph host["Host (or container on the host)"]
    mcp -- "fixed argv, no shell" --> xtool["xtool<br/>build · sign · install · launch"]
    mcp --> syslog["idevicesyslog"]
    mcp --> inst["ideviceinstaller"]
    xtool --> sdk[("iOS SDK<br/>~/.swiftpm")]
    xtool --> auth[("Apple sign-in<br/>~/.config/xtool")]
    xtool & syslog & inst --> usbmuxd["usbmuxd"]
  end
  usbmuxd -- USB --> phone["iPhone"]
  xtool -- HTTPS --> apple["Apple Developer Services"]
```

## Components

- **xtools-mcp** answers MCP over stdio, or over streamable HTTP at
  `/mcp`.[^main] It registers seven tools and maps each one to a fixed
  command line.[^tools]
- **xtool** compiles a project with SwiftPM and the Darwin SDK, signs it
  with the account it is signed in with, installs it and launches it.
  Between xtool's build and its install, xtools-mcp compiles the app's
  asset catalogs into `Assets.car`, which xtool cannot do on Linux; see
  [Use asset catalogs](how-to/asset-catalogs.md).
- **idevicesyslog** and **ideviceinstaller** (libimobiledevice) read the
  device log and find the bundle ID xtool installed an app under.
- **usbmuxd** on the host owns the USB connection to the phone. In the
  container image the host's socket is mounted, so the phone never needs to
  be passed into the container.[^dockerfile]

## Boundaries

- **Only configured projects.** A tool takes a project name and looks it up
  in the configuration; it never takes a path, a command or extra
  arguments. A device ID must look like one.[^tools]
- **No shell, no terminal.** Commands run with an argument list, stdin
  closed and their own process group. A cancel or a timeout (45 minutes for
  builds) ends the whole group, the compiler's children included. Where
  xtool would ask a question, the call fails with a hint instead of
  hanging.[^run]
- **One job at a time.** Builds of the same package would compete for its
  `.build` folder, so a second build or run is refused while one runs.[^tools]
- **The Apple account stays on the host.** The status tool reports only
  whether xtool is signed in, never the account.[^tools]
- **HTTP needs a token beyond loopback.** The server refuses to listen on
  another address without one and compares it in constant time.[^main]

## What an agent sees

The outcome of a command, the compiler errors with their code lines, the
end of the output, and the device log lines of the app's own process.
Whole build logs stay in the state directory and are read in pieces with
`build_log`.

# Citations

- `tools`: [The MCP tools](https://github.com/dateo/xtools-mcp/blob/main/tools.go)
- `run`: [Running commands](https://github.com/dateo/xtools-mcp/blob/main/run.go)
- `main`: [Transports and the token](https://github.com/dateo/xtools-mcp/blob/main/main.go)
- `dockerfile`: [The container image](https://github.com/dateo/xtools-mcp/blob/main/Dockerfile)

[^tools]: The MCP tools
[^run]: Running commands
[^main]: Transports and the token
[^dockerfile]: The container image
