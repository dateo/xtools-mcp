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
  - id: device
    resource: "https://github.com/dateo/xtools-mcp/blob/main/device.go"
    title: "Device control through go-ios"
  - id: insight
    resource: "https://github.com/dateo/xtools-mcp/blob/main/device_insight.go"
    title: "Crash reports, the app container and sysmontap through go-ios"
  - id: lease
    resource: "https://github.com/dateo/xtools-mcp/blob/main/lease.go"
    title: "One session at a time acting on a device"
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
    mcp --> goios["go-ios (in xtools-mcp)<br/>screen · input · crashes · files · perf"]
    mcp --> local["tesseract · llvm-symbolizer<br/>dsymutil · swift-demangle"]
    xtool --> sdk[("iOS SDK<br/>~/.swiftpm")]
    xtool --> auth[("Apple sign-in<br/>~/.config/xtool")]
    xtool & syslog & inst & goios --> usbmuxd["usbmuxd"]
  end
  usbmuxd -- USB --> phone["iPhone"]
  xtool -- HTTPS --> apple["Apple Developer Services"]
```

## Components

- **xtools-mcp** answers MCP over stdio, or over streamable HTTP at
  `/mcp`.[^main] It registers a fixed set of tools (see
  [Tools](reference/tools.md)) and maps each one to a fixed command line or
  a fixed device service.[^tools]
- **xtool** compiles a project with SwiftPM and the Darwin SDK, signs it
  with the account it is signed in with, installs it and launches it.
  Between xtool's build and its install, xtools-mcp compiles the app's
  asset catalogs into `Assets.car`, which xtool cannot do on Linux; see
  [Use asset catalogs](how-to/asset-catalogs.md).
- **idevicesyslog** and **ideviceinstaller** (libimobiledevice) read the
  device log and find the bundle ID xtool installed an app under.
- **go-ios**, built into xtools-mcp, reaches the phone's services: with
  device control the screen, touch input, launching and stopping apps, and
  CPU and memory samples (sysmontap); always the crash reports and the
  app's container (house_arrest), read only.[^device][^insight]
- **tesseract** reads the text on a screenshot for `find` and `tap_text`.
  **llvm-symbolizer**, **dsymutil** and **swift-demangle** name the app's
  frames in crash reports; each is optional and `status` says which are
  there.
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
- **One session acts on a device at a time.** A session that runs,
  launches, taps or stops an app holds the device until it has been idle
  for `lease_seconds`, disconnects or calls `release_device`; others are
  refused, and read-only tools work for everyone.[^lease]
- **The app's files are read only.** `app_files` reads the container of a
  configured project's app and cannot leave it or write.[^insight]
- **The Apple account stays on the host.** The status tool reports only
  whether xtool is signed in, never the account.[^tools]
- **HTTP needs a token beyond loopback.** The server refuses to listen on
  another address without one and compares it in constant time.[^main]

## What an agent sees

The outcome of a command, the compiler errors with their code lines, the
end of the output, and the device log lines of the app's own process. With
the newer tools also a summary of each crash, listings and pieces of the
app's files, CPU and memory samples, and the lines of text on the screen
with their positions.
Whole build logs stay in the state directory and are read in pieces with
`build_log`.

# Citations

- `tools`: [The MCP tools](https://github.com/dateo/xtools-mcp/blob/main/tools.go)
- `run`: [Running commands](https://github.com/dateo/xtools-mcp/blob/main/run.go)
- `main`: [Transports and the token](https://github.com/dateo/xtools-mcp/blob/main/main.go)
- `dockerfile`: [The container image](https://github.com/dateo/xtools-mcp/blob/main/Dockerfile)
- `device`: [Device control through go-ios](https://github.com/dateo/xtools-mcp/blob/main/device.go)
- `insight`: [Crash reports, the app container and sysmontap through go-ios](https://github.com/dateo/xtools-mcp/blob/main/device_insight.go)
- `lease`: [One session at a time acting on a device](https://github.com/dateo/xtools-mcp/blob/main/lease.go)

[^tools]: The MCP tools
[^run]: Running commands
[^main]: Transports and the token
[^dockerfile]: The container image
[^device]: Device control through go-ios
[^insight]: Crash reports, the app container and sysmontap through go-ios
[^lease]: One session at a time acting on a device
