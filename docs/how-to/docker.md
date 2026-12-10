---
type: How-to
title: "Run in Docker"
description: "Run xtools-mcp from its container image next to the host's usbmuxd, add it to a compose stack, do the one-time setup of the iOS SDK and the Apple sign-in, and check every step."
status: stable
tags: [how-to, docker]
sources:
  - id: dockerfile
    resource: "https://github.com/dateo/xtools-mcp/blob/main/Dockerfile"
    title: "The container image"
  - id: compose
    resource: "https://github.com/dateo/xtools-mcp/blob/main/compose.example.yaml"
    title: "The compose example"
  - id: main
    resource: "https://github.com/dateo/xtools-mcp/blob/main/main.go"
    title: "Flags and environment"
timestamp: "2026-12-10T14:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-10T14:00:00Z }
---

# Run in Docker

The image `ghcr.io/dateo/xtools-mcp` (linux/amd64 and linux/arm64)
contains xtools-mcp, xtool, the Swift toolchain xtool needs,
libimobiledevice's tools, tesseract (English and German) and LLVM 18 for
naming crash frames.[^dockerfile] The host keeps only two things: the
USB connection (usbmuxd) and the repositories. Everything else, the Apple
sign-in and the iOS SDK included, lives in a Docker volume.

```mermaid
flowchart LR
  agent["Agent container"] -- "HTTP :8766 + token" --> c["xtools-mcp container"]
  c -- "/var/run/usbmuxd (socket)" --> u["usbmuxd on the host"] -- USB --> p["iPhone"]
  c --- r[("repositories<br/>same path as on the host")]
  c --- d[("volume /data<br/>sign-in, SDK, logs")]
```

Each step ends with a check. Do not go on until the check passes.

## What you need

- A Linux host with Docker and Docker Compose, and about 40 GB of free disk
  space for Xcode and the SDK.
- An iPhone and a USB cable that carries data.
- The Xcode `.xip` that matches the image's xtool (Xcode 27.1 for
  xtool 1.24) from
  [developer.apple.com/download/all](https://developer.apple.com/download/all/?q=Xcode).
- An App Store Connect API key, or an Apple ID: see
  [Sign in to Apple](sign-in.md).

## Step 1: Prepare the host

1. Install usbmuxd (and, for the checks, libimobiledevice's tools):

       sudo apt-get install usbmuxd libimobiledevice-utils

2. Unlock the iPhone, plug it in, tap **Trust This Computer** and enter the
   passcode. If the phone does not ask, run `idevicepair pair`.

**Check:**

    ls -l /var/run/usbmuxd
    # srw-rw-rw- 1 root root 0 … /var/run/usbmuxd
    idevicepair validate
    # SUCCESS: Validated pairing with device 00008110-…

The socket only exists while usbmuxd runs, which udev starts when a phone
is plugged in. To keep it running without a phone, run
`sudo systemctl enable --now usbmuxd` (on some distributions it is
started on demand only; plugging the phone in starts it again).

## Step 2: Write the files

Make a folder for the service, for example `~/xtools-mcp`, with three
files.

**`compose.yaml`**, based on `compose.example.yaml`:[^compose]

```yaml
services:
  xtools-mcp:
    image: ghcr.io/dateo/xtools-mcp:0.1.0
    user: "1000:1000"               # id -u and id -g of the repositories' owner
    environment:
      XTOOLS_MCP_TOKEN: ${XTOOLS_MCP_TOKEN:?set a token in .env}
    volumes:
      - /var/run/usbmuxd:/var/run/usbmuxd
      - /home/me/src:/home/me/src   # the same path inside and outside
      - ./config.json:/etc/xtools-mcp/config.json:ro
      - xtools-data:/data
    expose:
      - "8766"
    restart: unless-stopped

volumes:
  xtools-data:
```

- **`user`** must own the repositories: builds write `.build/` and
  `xtool/` into them. Find the values with `id -u` and `id -g`.
- **The repositories** must appear at the same path as on the host and in
  the agent's container, so a path in an error message means the same file
  everywhere.
- **`expose`** makes the port reachable for the other services of the
  same compose project only. To reach it from the host, add
  `ports: ["127.0.0.1:8766:8766"]` instead.

**`config.json`**, the [configuration](../reference/configuration.md),
with paths as the container sees them:

```json
{ "projects": { "my-app": { "path": "/home/me/src/my-app" } } }
```

**`.env`**, with a new token:

    echo "XTOOLS_MCP_TOKEN=$(openssl rand -hex 32)" > .env
    chmod 600 .env

**Check:**

    docker compose config --quiet && echo ok
    docker compose pull

## Step 3: Install the iOS SDK

Put the `.xip` in a folder, for example `~/Downloads`, and let xtool
build the SDK into the volume. This takes 10 to 30 minutes:

    docker compose run --rm -v ~/Downloads:/xip:ro --entrypoint xtool \
      xtools-mcp sdk install /xip/Xcode_27.1.xip

**Check:**

    docker compose run --rm --entrypoint swift xtools-mcp sdk list
    # darwin

The `.xip` is no longer needed afterwards.

## Step 4: Sign in to Apple

With an App Store Connect API key (put the `.p8` file in a folder of its
own, for example `~/keys`):

    docker compose run --rm -it -v ~/keys:/key:ro --entrypoint xtool \
      xtools-mcp auth login --mode key

xtool asks for the **Key ID**, the **Issuer ID** and the key path; enter
`/key/AuthKey_<Key ID>.p8`. xtool copies the key into `/data`, so the
folder can be unmounted (and the file kept somewhere safe) afterwards.

With an Apple ID instead: `… auth login --mode password`, then the Apple
ID, the password and the two-factor code. Details and the trade-offs are in
[Sign in to Apple](sign-in.md).

**Check:**

    docker compose run --rm --entrypoint xtool xtools-mcp auth status
    # Logged in.

## Step 5: Run each project once by hand

The first build of a project asks questions an agent cannot answer, for
example which old certificate to revoke. Run it once interactively:

    docker compose run --rm -it -w /home/me/src/my-app --entrypoint xtool \
      xtools-mcp dev run

**Check:** the build ends with the app installed, and the app is on the
phone's home screen.

## Step 6: Start the server

    docker compose up -d

**Check:**

    docker compose ps
    # xtools-mcp … Up
    docker compose logs xtools-mcp
    # xtools-mcp: serving 1 project(s) at http://0.0.0.0:8766/mcp
    docker compose exec xtools-mcp sh -c 'curl -s http://127.0.0.1:8766/healthz'
    # ok

## Step 7: Connect the agent

The server listens on port 8766 at `/mcp` and needs the token from
`.env`.[^main] For an agent in the same compose project the address is
`http://xtools-mcp:8766/mcp`. For Claude Code:

    claude mcp add --scope user --transport http xtools http://xtools-mcp:8766/mcp \
      --header "Authorization: Bearer <token from .env>"

Builds take minutes: give the agent a long tool timeout, for Claude Code
`MCP_TOOL_TIMEOUT=2700000` (45 minutes, in milliseconds).

**Check:** `/mcp` in Claude Code shows **xtools** as connected, and asking
it to call the `status` tool lists your project, the iPhone, `darwin`
and *Signed in to Apple Developer Services: true*.

## Running without compose

The same with `docker run`, published on loopback only:

    docker volume create xtools-data
    docker run -d --name xtools-mcp --restart unless-stopped \
      --user "$(id -u):$(id -g)" \
      -e XTOOLS_MCP_TOKEN="$(openssl rand -hex 32 | tee ~/.config/xtools-mcp-token)" \
      -v /var/run/usbmuxd:/var/run/usbmuxd \
      -v "$HOME/src:$HOME/src" \
      -v "$PWD/config.json:/etc/xtools-mcp/config.json:ro" \
      -v xtools-data:/data \
      -p 127.0.0.1:8766:8766 \
      ghcr.io/dateo/xtools-mcp:0.1.0

The setup steps 3 to 5 work the same with
`docker run --rm -it -v xtools-data:/data … --entrypoint xtool ghcr.io/dateo/xtools-mcp:0.1.0 …`.

## Updating, backing up and removing

- **Update:** change the image tag, then `docker compose pull && docker compose up -d`.
  A new xtool may need a newer Xcode: repeat step 3 with the new `.xip`.
- **Back up:** the volume holds the sign-in (your API key) and the SDK.
  Treat a backup of it like the key:

      docker run --rm -v xtools-data:/data -v "$PWD":/backup busybox \
        tar czf /backup/xtools-data.tgz -C /data .

- **Sign out:** `docker compose run --rm --entrypoint xtool xtools-mcp auth logout`,
  and revoke the key in App Store Connect if you no longer use it.
- **Remove:** `docker compose down --volumes` deletes the container and the
  volume with the sign-in and the SDK.

If something fails, see [Troubleshooting](../troubleshooting.md).

# Citations

- `dockerfile`: [The container image](https://github.com/dateo/xtools-mcp/blob/main/Dockerfile)
- `compose`: [The compose example](https://github.com/dateo/xtools-mcp/blob/main/compose.example.yaml)
- `main`: [Flags and environment](https://github.com/dateo/xtools-mcp/blob/main/main.go)

[^dockerfile]: The container image
[^compose]: The compose example
[^main]: Flags and environment
