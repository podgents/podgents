---
name: agent-desktop
description: Drive desktop apps on this computer through the accessibility tree. Use when a task needs to read or operate a native app window (Finder, a mail client, an editor) rather than a web page, including clicking, typing, reading visible text, or checking what an app shows.
allowed-tools: Bash(agent-desktop:*)
---

# agent-desktop

`agent-desktop` exposes a native app's accessibility tree as JSON with a ref for every element
the agent can act on. Act on a ref, take a snapshot again, and repeat. It is headless by default:
ref actions use the accessibility API without moving the pointer or stealing focus.

## Loop

```bash
agent-desktop status                       # platform, permissions, supported surfaces
agent-desktop snapshot --app Finder -i     # interactive elements only
agent-desktop click @s8f3k2p9:e8
agent-desktop snapshot --app Finder -i     # observe again to verify
```

Every command prints one JSON envelope with `ok`, `command`, and either `data` or `error`.

## Refs belong to their snapshot

Refs look like `@s8f3k2p9:e8`. Reusing one after the UI changed returns `STALE_REF` or
`AMBIGUOUS_TARGET`: snapshot again and use the new refs. Several windows also produce
`AMBIGUOUS_TARGET`; pick one with `--window-id` from `error.details`.

## Dense apps

Map first with `snapshot --skeleton --app Slack -i --compact`, then drill into one region with
`snapshot --root @s8f3k2p9:e3 -i --compact`.

## Input

`type`, `set-value`, and `clipboard-set` accept `--stdin`, which keeps text out of the process
arguments. Use that for secrets, and pass text through a separate command rather than a batch.

## Foreground actions

Stay headless by default. When an action requires the foreground (`POLICY_DENIED`, focus checks,
`--headed`, `focus-window`, `launch --activate`, double-click, hover, drag, or pointer input),
PodGents asks the user before switching apps and restores their previous window automatically.

For multi-step foreground sequences on the same app, acquire one lease so the user is only asked
once, then release it as soon as the foreground steps finish:

```bash
podgents desktop foreground request --app Notes --reason "Export report"
# run the required --headed commands
podgents desktop foreground release
```

If the response reports `FOREGROUND_DENIED`, `FOREGROUND_TIMEOUT`, or `FOREGROUND_REVOKED`, stop
retrying foreground actions and let the user know.

## Permissions

On macOS the CLI needs the Accessibility grant. `agent-desktop permissions --guide` walks through
it. `status` reports what is currently granted; a missing grant makes ref actions fail, so check it
before reporting that an app is unresponsive.

Snapshots, clipboard reads, screenshots, and command output can contain private content from the
user's desktop. Keep that material out of public messages and uploads.
