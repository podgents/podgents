# Third-Party Notices

PodGents distributes the components below as part of its server image and desktop
application. Each component remains licensed under its own terms; the PodGents
License, including its Additional Conditions, does not apply to them.

## Bundled runtimes

| Component | License |
| --- | --- |
| [Pi (`@earendil-works/pi-coding-agent`)](https://www.npmjs.com/package/@earendil-works/pi-coding-agent) | MIT |
| [agent-browser](https://www.npmjs.com/package/agent-browser) | Apache-2.0 |
| [agent-desktop](https://www.npmjs.com/package/agent-desktop) | Apache-2.0 |
| [QuickJS WASI (`quickjs-wasi`)](https://www.npmjs.com/package/quickjs-wasi) | MIT |
| [Photon (`@silvia-odwyer/photon-node`)](https://www.npmjs.com/package/@silvia-odwyer/photon-node) | Apache-2.0 |
| [XGB (`github.com/jezek/xgb`)](https://github.com/jezek/xgb) | BSD-3-Clause |
| [BoxLite CLI (`boxlite-ai/boxlite`, optional on-demand download)](https://github.com/boxlite-ai/boxlite) | Apache-2.0 |

Pi, agent-browser, and agent-desktop versions are pinned in `versions.env`;
BoxLite CLI (`BOXLITE_VERSION`) is downloaded on demand only when the optional
Linux virtual desktop is enabled on supported hosts (excluding `apps/`).
QuickJS WASI and Photon are the versions required by the pinned Pi release.
The Apache License 2.0 text that covers the Apache-2.0 components is included in
`LICENSE`.

## Windows desktop shell

The x64 installer includes an unmodified subset of [PortableGit 2.56.1.2](https://github.com/git-for-windows/git/releases/tag/v2.56.1.windows.2)
under `runtime/bash`: Git for Windows launchers (GPL-2.0), GNU Bash and
command-line utilities (GPL-3.0-or-later and other licenses), and MSYS2 runtime
libraries. See `LICENSE.txt`, `usr/share/licenses` (including the GNU GPL v3 text
in `gcc-libs/COPYING3`), and `ucrt64/share/licenses` in that directory.

Source packages: [Bash](https://github.com/git-for-windows/pacman-repo/releases/download/2026-10-27T20-52-36.106406400Z/bash-5.3.020-1.src.tar.gz),
[MSYS2 runtime](https://github.com/git-for-windows/pacman-repo/releases/download/2026-11-13T16-04-19.968870900Z/msys2-runtime-3.6.12-1.src.tar.gz),
[Git for Windows package sources](https://github.com/git-for-windows/pacman-repo/releases)
and [MSYS2 sources](https://repo.msys2.org/msys/sources/). The included
`etc/package-versions.txt` is the upstream package manifest for the release;
[Git for Windows' source collector](https://github.com/git-for-windows/build-extra/blob/main/get-sources.sh)
resolves that manifest to source archives and build instructions.

## MIT License

Copyright (c) 2026 Earendil Inc. (Pi)

Copyright (c) 2026 Vercel, Inc. (quickjs-wasi wrapper)

Copyright (c) 2017-2026 Fabrice Bellard (QuickJS-NG)
Copyright (c) 2017-2024 Charlie Gordon (QuickJS-NG)
Copyright (c) 2023-2026 Ben Noordhuis (QuickJS-NG)
Copyright (c) 2023-2026 Saúl Ibarra Corretgé (QuickJS-NG)

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
