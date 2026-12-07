# Security policy

## Reporting a vulnerability

Please report vulnerabilities **privately** through GitHub:
[Report a vulnerability](https://github.com/dateo/xtools-mcp/security/advisories/new)
(the **Security** tab, then **Report a vulnerability**). Do not open a
public issue.

Include what is affected, how to reproduce it and what an attacker could
do. We aim to acknowledge a report within 7 days and to agree on a fix and
a disclosure date with you.

## Supported versions

Only the latest release receives fixes.

## Scope

xtools-mcp runs commands on the machine the iPhone is attached to, with the
Apple account xtool is signed in with. Reports about these are in scope:

- a tool running a command, path or argument the configuration does not
  allow;
- the HTTP transport accepting a request without the right token;
- the Apple account, a token or a key leaking through a tool's result or a
  log.

Vulnerabilities in xtool, Swift or libimobiledevice belong to those
projects.
