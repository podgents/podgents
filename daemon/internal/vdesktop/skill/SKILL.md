---
name: virtual-desktop
description: Operate the machine's optional isolated Linux virtual desktop via `vdesktop` without stealing host mouse, keyboard, or window focus. Coexists with host `agent-desktop` and `agent-browser` in the same task.
allowed-tools: Bash(vdesktop:*)
---

# virtual-desktop

This machine has an isolated Linux virtual desktop enabled (`PODGENTS_VIRTUAL_DESKTOP=1`).
It runs alongside the host desktop without conflict: call `agent-desktop` for native host apps
and `vdesktop` for isolated Linux GUI apps or headed browser flows. Both can be used in the same run.

## Commands

```bash
vdesktop status                                      # state, backend, resolution, /workspace mount
vdesktop desktop status                              # agent-desktop accessibility probe inside Linux desktop
vdesktop desktop launch xterm                        # start a Linux GUI app inside the virtual display
vdesktop desktop snapshot --app xterm -i             # observe Linux accessibility tree
vdesktop desktop click @ref                          # semantic click inside virtual desktop
vdesktop desktop double-click --headed @ref          # physical input is safe here (never steals host focus)
vdesktop browser open https://example.com --headed   # run a visible browser inside the virtual desktop
vdesktop run -- ls -la /workspace                    # execute any shell command inside the desktop session
vdesktop copy-in ./local.txt /home/podgents/a.txt    # copy file from host into virtual desktop
vdesktop copy-out /home/podgents/out.png ./out.png   # copy file from virtual desktop back to host
```

## Notes

- The first `vdesktop desktop|browser|run` call automatically wakes a sleeping virtual desktop.
- `--headed` physical actions (double-click, hover, drag, menus, shortcuts) inside `vdesktop desktop`
  stay strictly inside the isolated display and never interrupt the user's host desktop.
- When workspace sharing is enabled, the current run directory is mounted at `/workspace`.
- To request human takeover on the virtual desktop (e.g. login or captcha), pass `--session vdesktop`
  to `podgents bot takeover request`.
