const path = require("node:path");

const updateUrl = process.env.PODGENTS_DESKTOP_UPDATE_URL?.trim();
const serverUrl = process.env.PODGENTS_DESKTOP_SERVER_URL?.trim() || "";
// Checkout this build came from, so the app can rebuild itself from the same tree.
const repoPath = path.resolve(__dirname, "..");
const targetPlatform = process.env.PODGENTS_DESKTOP_TARGET_PLATFORM?.trim();
const targetArch = process.env.PODGENTS_DESKTOP_ARCH?.trim();
// An in-app update packages into a scratch directory, so only normal builds write to release/.
const buildDir = process.env.PODGENTS_DESKTOP_BUILD_DIR?.trim();

/**
 * Notarization runs only when the credentials electron-builder understands are present:
 *   - Apple ID: APPLE_ID, APPLE_APP_SPECIFIC_PASSWORD, APPLE_TEAM_ID
 *   - API key:  APPLE_API_KEY, APPLE_API_KEY_ID, APPLE_API_ISSUER
 * Without them the build stays unsigned or development-signed; scripts/package.mjs then removes
 * update metadata and points users to scripts/install-desktop.sh.
 */
const hasAppleIdCredentials = Boolean(
  process.env.APPLE_ID && process.env.APPLE_APP_SPECIFIC_PASSWORD && process.env.APPLE_TEAM_ID,
);
const hasApiKeyCredentials = Boolean(
  process.env.APPLE_API_KEY && process.env.APPLE_API_KEY_ID && process.env.APPLE_API_ISSUER,
);
const isUnsignedMacBuild =
  targetPlatform === "darwin" && !(hasAppleIdCredentials || hasApiKeyCredentials);

/**
 * Repository builds update from GitHub releases; server builds set PODGENTS_DESKTOP_UPDATE_URL
 * to a generic feed and may bake their own instance address into the package.
 */
module.exports = {
  appId: "ai.podgents.desktop",
  productName: "PodGents",
  copyright: `Copyright © ${new Date().getFullYear()} PodGents`,
  directories: {
    output: buildDir ? path.resolve(__dirname, "..", buildDir) : "release",
    buildResources: "build",
  },
  files: [
    "dist/**/*",
    "setup/**/*",
    "stage/**/*",
    "build/icon.png",
    "build/trayTemplate.png",
    "build/trayTemplate@2x.png",
    "package.json",
    "!node_modules/**/*.map",
    "!node_modules/**/*.d.ts",
    "!node_modules/**/*.d.mts",
    "!node_modules/**/*.d.cts",
    "!node_modules/**/*.tsbuildinfo",
    "!node_modules/**/README*",
    "!node_modules/**/readme*",
    "!node_modules/**/CHANGELOG*",
    "!node_modules/**/HISTORY*",
    "!node_modules/**/CONTRIBUTING*",
    "!node_modules/**/test/**",
    "!node_modules/**/tests/**",
    "!node_modules/**/__tests__/**",
    "!node_modules/**/docs/**",
    "!node_modules/**/doc/**",
    "!node_modules/**/example/**",
    "!node_modules/**/examples/**",
    "!node_modules/**/.github/**",
    "!node_modules/**/tsconfig*.json",
    "!node_modules/**/range.bnf",
    "!node_modules/js-yaml/dist/**",
    "!node_modules/**/js-yaml/bin/**",
    "!node_modules/**/semver/bin/**",
  ],
  compression: "maximum",
  electronLanguages: ["en", "zh_CN", "zh_TW"],
  // Daemon, Pi, the bundled tools, the license notices, and the macOS installer live outside the asar.
  extraResources: [
    { from: "runtime", to: "runtime", filter: ["**/*"] },
    { from: "assets/cursor", to: "cursor", filter: ["*.png"] },
    { from: "../LICENSE", to: "LICENSE" },
    { from: "../NOTICE", to: "NOTICE" },
    { from: "../THIRD_PARTY_NOTICES.md", to: "THIRD_PARTY_NOTICES.md" },
    { from: "../scripts/install-desktop.sh", to: "install-desktop.sh" },
  ],
  extraMetadata: {
    main: "dist/main.js",
    podgents: {
      serverUrl,
      repoPath,
    },
  },
  asar: true,
  npmRebuild: false,
  afterSign: "scripts/after-sign-mac.cjs",
  artifactName: "PodGents-${version}-${os}-${arch}.${ext}",
  mac: {
    // Keep macOS ZIP on fast Deflate so local self-updates avoid 7za multi-pass stalls; DMG uses UDBZ below.
    compression: "normal",
    category: "public.app-category.productivity",
    darkModeSupport: true,
    icon: "build/icon-mac.png",
    hardenedRuntime: true,
    gatekeeperAssess: false,
    entitlements: "build/entitlements.mac.plist",
    entitlementsInherit: "build/entitlements.mac.plist",
    notarize: hasAppleIdCredentials || hasApiKeyCredentials,
    // The packaged runtime contains one platform/arch; Apple silicon is the supported package
    // until the build stages a separate runtime per architecture.
    target: [
      { target: "dmg", arch: ["arm64"] },
      { target: "zip", arch: ["arm64"] },
    ],
  },
  dmg: {
    format: "UDBZ",
  },
  win: {
    icon: "build/icon.png",
    // Embed requireAdministrator in the PE manifest so Windows launches PodGents elevated by default.
    requestedExecutionLevel: "requireAdministrator",
    target: [{ target: "nsis", arch: ["x64"] }],
  },
  nsis: {
    oneClick: false,
    // Install per-machine so elevated installs, upgrades, and uninstalls can stop a running elevated app.
    perMachine: true,
    packElevateHelper: true,
    allowToChangeInstallationDirectory: true,
    createDesktopShortcut: true,
    deleteAppDataOnUninstall: false,
  },
  linux: {
    category: "Development",
    icon: "build/icon.png",
    synopsis: "PodGents desktop client",
    target: [{ target: "AppImage", arch: targetArch ? [targetArch] : ["x64", "arm64"] }],
  },
  ...(isUnsignedMacBuild
    ? {}
    : {
        publish: updateUrl
          ? [{ provider: "generic", url: updateUrl.replace(/\/+$/, "") }]
          : [{ provider: "github", owner: "podgents", repo: "podgents" }],
      }),
};
