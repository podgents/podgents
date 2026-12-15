import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Keep the Git Bash launcher and its MSYS layout, not Git, its credential helpers or a second
// set of desktop tools. The launcher sets HOME, MSYSTEM and PATH for the shell's children.
const commands = `awk base64 basename bash cat chmod cmp cp cut cygpath cygwin-console-helper date
  diff dirname du echo env expr false find gawk grep gzip head id ln ls mkdir mktemp mv nproc paste
  patch printf ps pwd readlink realpath rm rmdir sed seq sh sha256sum sleep sort split stat tail tar
  tee test timeout touch tr true uname uniq wc which whoami xargs`;
const libraries = `msys-2.0 msys-gcc_s-seh-1 msys-gmp-10 msys-iconv-2 msys-intl-8 msys-mpfr-6
  msys-ncursesw6 msys-pcre2-8-0 msys-readline8`;
const files = [
  "bin/bash.exe", "bin/sh.exe", "etc/fstab", "etc/nsswitch.conf", "etc/package-versions.txt",
  "LICENSE.txt", "usr/share/licenses", "ucrt64/share/licenses",
  ...commands.split(/\s+/).map((name) => `usr/bin/${name}.exe`),
  ...libraries.split(/\s+/).map((name) => `usr/bin/${name}.dll`),
];

export async function stageWindowsBash(runtime, cache, pins) {
  const version = pins.PORTABLE_GIT_VERSION;
  const match = /^(\d+\.\d+\.\d+)(?:\.(\d+))?$/.exec(version);
  if (!match || !/^[0-9a-f]{64}$/.test(pins.PORTABLE_GIT_SHA256)) {
    throw new Error("Invalid PortableGit version or SHA-256 in versions.env");
  }
  const tag = `v${match[1]}.windows.${match[2] ?? "1"}`;
  const name = `PortableGit-${version}-64-bit.7z.exe`;
  const url = `https://github.com/git-for-windows/git/releases/download/${tag}/${name}`;
  const response = await fetch(url, { signal: AbortSignal.timeout(300_000) });
  if (!response.ok) throw new Error(`Failed to download ${name}: HTTP ${response.status}`);
  const bytes = Buffer.from(await response.arrayBuffer());
  if (createHash("sha256").update(bytes).digest("hex") !== pins.PORTABLE_GIT_SHA256) {
    throw new Error(`SHA-256 mismatch for ${name}`);
  }

  // Use electron-builder's host 7-Zip even for cross-builds. Never execute the self-extractor.
  const { getPath7za } = await import("app-builder-lib/out/toolsets/7zip.js");
  const archive = path.join(cache, name);
  const root = path.join(runtime, "bash");
  fs.writeFileSync(archive, bytes);
  execFileSync(await getPath7za(), ["x", "-y", `-o${root}`, archive, ...files]);
  // The wrapper locates the installation root by looking for ucrt64/bin. Keep it in the installer.
  const marker = path.join(root, "ucrt64", "bin", "README.txt");
  fs.mkdirSync(path.dirname(marker), { recursive: true });
  fs.writeFileSync(marker, "Git Bash uses this directory to locate its MSYS runtime.\n");
  verifyWindowsBash(runtime);
}

export function verifyWindowsBash(runtime) {
  const root = path.join(runtime, "bash");
  for (const file of [...files, "ucrt64/bin/README.txt", "usr/share/licenses/gcc-libs/COPYING3"]) {
    if (!fs.existsSync(path.join(root, file))) throw new Error(`Missing Windows Bash component: ${file}`);
  }
  if (process.platform !== "win32") return;
  // A developer's Git installation must not mask a missing tool in the package.
  const probe = [
    "set -eo pipefail",
    "[[ -n $BASH_VERSION ]]",
    "sleep 0",
    "ls /usr/bin > /dev/null",
    "echo 123 | sed s/1/4/ | awk '{print $1}' | grep -qx 423",
  ].join("; ");
  execFileSync(path.join(root, "bin", "bash.exe"), ["-c", probe], {
    env: {
      SystemRoot: process.env.SystemRoot,
      PATH: path.join(process.env.SystemRoot, "System32"),
      USERPROFILE: process.env.USERPROFILE,
      TEMP: process.env.TEMP,
      TMP: process.env.TMP,
    },
    windowsHide: true,
    timeout: 30_000,
  });
}
