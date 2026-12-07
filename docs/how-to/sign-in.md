---
type: How-to
title: "Sign in to Apple"
description: "Choose between an App Store Connect API key and an Apple ID, create and store the key, sign xtool in, check it, and rotate or revoke the access later."
status: stable
tags: [how-to, signing, apple]
timestamp: "2026-12-07T08:00:00Z"
generated: { by: docs-agent/1, at: 2026-12-07T08:00:00Z }
---

# Sign in to Apple

xtool needs an Apple Developer account to sign apps: it creates the
development certificate, registers the App IDs and the phone, and makes the
provisioning profiles. xtools-mcp never sees that account. Its `status`
tool only reports whether xtool is signed in.

## Choose a sign-in

| | API key (`--mode key`) | Apple ID (`--mode password`) |
| --- | --- | --- |
| Needs | Paid Apple Developer Program membership | Any Apple ID |
| Uses | Apple's public App Store Connect API | Apple's private sign-in APIs |
| Two-factor prompts | none | at sign-in |
| Revoke without changing your password | yes, per key | no |
| Capabilities such as push or network extensions | yes | no (free accounts cannot sign them) |
| Free account limits | none | 7-day profiles, 3 apps per device |

Use an **API key** whenever you have a paid membership, and always for a
server or a container. Use an Apple ID only for a free account; xtool's
authors suggest a separate Apple ID for that.

## With an App Store Connect API key

### 1. Create the key

You need the **Account Holder** or **Admin** role in the team to create
team keys.

1. Sign in to [App Store Connect](https://appstoreconnect.apple.com) and
   open **Users and Access**.
2. Open the **Integrations** tab and choose **Team Keys** (App Store
   Connect API).
3. If it is your first key, request access to the API and accept the terms.
4. Click **+** (Generate API Key).
5. Name it after where it is used, for example *xtools-mcp on build-host*,
   so you know which key to revoke later.
6. Choose the role **App Manager**, as xtool recommends: it can register
   App IDs and devices and manage certificates and profiles. Choose
   **Admin** only if xtool reports a missing permission.
7. Click **Generate**.

### 2. Note the IDs and download the key

On the Team Keys page:

- the **Issuer ID** is shown above the list (a UUID, the same for all keys
  of the team);
- the **Key ID** is in the key's row (10 characters, for example
  `2X9R4HXF34`);
- **Download** gives `AuthKey_<Key ID>.p8`. Apple offers the download
  **only once**.

Store the file like a password:

    mkdir -p ~/keys && chmod 700 ~/keys
    mv ~/Downloads/AuthKey_2X9R4HXF34.p8 ~/keys/
    chmod 600 ~/keys/AuthKey_2X9R4HXF34.p8

Never commit it; this repository's `.gitignore` excludes `*.p8`.

### 3. Sign xtool in

On a host:

    xtool auth login --mode key

In the container, with the key folder mounted (see
[Run in Docker](docker.md#step-4-sign-in-to-apple)):

    docker compose run --rm -it -v ~/keys:/key:ro --entrypoint xtool \
      xtools-mcp auth login --mode key

xtool asks:

    Key ID: 2X9R4HXF34
    Issuer ID: 69a6de7e-…
    Key path: /home/me/keys/AuthKey_2X9R4HXF34.p8      (in the container: /key/AuthKey_2X9R4HXF34.p8)

It checks that the file is a valid key and saves the sign-in, the key
included, in `~/.config/xtool` (in the container: the `/data` volume).

`xtool setup` asks the same questions as part of the first setup.

## With an Apple ID

    xtool auth login --mode password

xtool asks for the Apple ID, the password, and the two-factor code sent to
your devices. It keeps a session token, not the password, in
`~/.config/xtool`. When Apple ends the session, sign in again.

With a free account:

- apps expire after 7 days and must be installed again (`run` does that);
- the phone asks you to trust the developer once: Settings › General ›
  VPN & Device Management, then your Apple ID, then **Trust**.

## Check the sign-in

    xtool auth status
    # Logged in.
    # …

Through the agent: the `status` tool says *Signed in to Apple Developer
Services: true*. The first `run` of a project then shows xtool creating or
reusing the certificate and the profile.

## Rotate, sign out and revoke

- **Sign out:** `xtool auth logout`. This deletes the saved sign-in, not
  the key at Apple.
- **Rotate a key:** create a new key, sign in with it
  (`xtool auth login --mode key` replaces the old sign-in), then revoke
  the old one.
- **Revoke a key:** App Store Connect › Users and Access › Integrations ›
  Team Keys, then **Revoke** next to the key. Every copy of it stops
  working at once, including a lost backup of the Docker volume.
- **A lost device or volume:** revoke the key first, then sign in again
  wherever you still need it.

## What the sign-in is not for

xtool uses the developer services: certificates, App IDs, devices and
provisioning profiles. It does not upload builds to App Store Connect or
TestFlight, and it does not change your apps' store listings. Apps it
installs carry a bundle ID of the form `XTL-<id>.<bundle ID>`.
