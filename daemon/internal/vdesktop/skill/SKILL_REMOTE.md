---
name: "virtual-desktop"
description: "Operate an on-demand isolated Linux virtual desktop allocated from the workspace pool via `vdesktop`."
allowed-tools: Bash(vdesktop:*)
---

# virtual-desktop

This Bot has access to an isolated Linux virtual desktop allocated dynamically from the workspace pool (`PODGENTS_VIRTUAL_DESKTOP=1`, `PODGENTS_VIRTUAL_DESKTOP_MODE=remote`).

## Commands

```bash
vdesktop status                                      # active lease, host machine, state, resolution, pool capacity
vdesktop start                                       # explicitly acquire and wake a desktop from the pool
vdesktop desktop status                              # agent-desktop accessibility probe inside Linux desktop
vdesktop desktop launch xterm                        # start a Linux GUI app inside the virtual display
vdesktop desktop snapshot --app xterm -i             # observe Linux accessibility tree
vdesktop desktop click @ref                          # semantic click inside virtual desktop
vdesktop desktop double-click --headed @ref          # physical input inside the isolated display
vdesktop browser open https://example.com --headed   # run a visible browser inside the virtual desktop
vdesktop run -- ls -la /home/podgents                # execute a shell command inside the desktop session
vdesktop copy-in ./local.txt /home/podgents/a.txt    # transfer a file into the remote desktop (max 16 MiB)
vdesktop copy-out /home/podgents/out.png ./out.png   # transfer a file back from the remote desktop (max 16 MiB)
vdesktop reset                                       # wipe desktop data and start fresh while keeping the lease
vdesktop release                                     # stop, wipe, and return the desktop to the workspace pool
```

## Notes

- The first `vdesktop desktop|browser|run|copy-in` call automatically leases and starts a desktop from the pool.
- Your lease is kept alive across turns and human takeovers until idle timeout expires or you call `vdesktop release`.
- Remote pool desktops do **not** bind-mount your local run directory; use `vdesktop copy-in` and `vdesktop copy-out` to move files.
- To request human takeover (for example login or captcha), pass `--session vdesktop` to `podgents bot takeover request`.
