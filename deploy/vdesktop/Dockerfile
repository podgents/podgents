# Multi-architecture lightweight Linux virtual desktop image for PodGents.
# Includes Xvfb, MIT-licensed Fluxbox, Ubuntu 24.04 at-spi2-core (2.52+, with fix dc0dc33),
# pinned agent-desktop and agent-browser CLIs, and the pure-Go x11stage streamer.

FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS x11stage-builder
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src
COPY contracts/go ./contracts/go
COPY daemon/go.mod daemon/go.sum ./daemon/
WORKDIR /src/daemon
RUN go mod download
COPY daemon/cmd/x11stage ./cmd/x11stage
COPY daemon/internal/x11stage ./internal/x11stage
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/x11stage ./cmd/x11stage

FROM ubuntu:24.04
ARG TARGETARCH
ARG AGENT_DESKTOP_VERSION=1.4.0
ARG AGENT_BROWSER_VERSION=0.45.0
ARG NPM_REGISTRY=https://registry.npmjs.org

ENV DEBIAN_FRONTEND=noninteractive

RUN apt-get update && apt-get install -y --no-install-recommends \
        at-spi2-core \
        ca-certificates \
        curl \
        dbus-x11 \
        fluxbox \
        fonts-dejavu-core \
        fonts-wqy-zenhei \
        jq \
        libatk-adaptor \
        libgtk-3-0 \
        libx11-6 \
        libxtst6 \
        procps \
        tini \
        xvfb \
        xterm \
    && rm -rf /var/lib/apt/lists/*

# Install pinned Apache-2.0 agent-desktop and agent-browser binaries matching versions.env.
RUN set -eux; \
    case "${TARGETARCH}" in \
      amd64) ad_bin="agent-desktop-linux-x64"; ad_clip="agent-desktop-linux-clipboard-owner-linux-x64"; ab_pkg="@agent-browser/cli-linux-x64-gnu" ;; \
      arm64) ad_bin="agent-desktop-linux-arm64"; ad_clip="agent-desktop-linux-clipboard-owner-linux-arm64"; ab_pkg="@agent-browser/cli-linux-arm64-gnu" ;; \
      *) echo "unsupported arch: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    tmp="$(mktemp -d)"; \
    ad_url="$(curl -fsSL "${NPM_REGISTRY}/agent-desktop/${AGENT_DESKTOP_VERSION}" | jq -r '.dist.tarball')"; \
    curl -fsSL "${ad_url}" | tar -xz -C "${tmp}"; \
    find "${tmp}" -type f -name "${ad_bin}" -exec install -m 0755 {} /usr/local/bin/agent-desktop \;; \
    find "${tmp}" -type f -name "${ad_clip}" -exec install -m 0755 {} /usr/local/bin/agent-desktop-linux-clipboard-owner \;; \
    rm -rf "${tmp:?}"/*; \
    ab_url="$(curl -fsSL "${NPM_REGISTRY}/${ab_pkg}/${AGENT_BROWSER_VERSION}" | jq -r '.dist.tarball')"; \
    curl -fsSL "${ab_url}" | tar -xz -C "${tmp}"; \
    install -m 0755 "${tmp}/package/bin/agent-browser" /usr/local/bin/agent-browser; \
    rm -rf "${tmp}"; \
    test -x /usr/local/bin/agent-desktop; \
    test -x /usr/local/bin/agent-browser

COPY --from=x11stage-builder /out/x11stage /usr/local/bin/x11stage
COPY deploy/vdesktop/entrypoint.sh /usr/local/bin/vdesktop-entrypoint
COPY deploy/vdesktop/vdesktop-env.sh /usr/local/bin/vdesktop-env
COPY deploy/vdesktop/THIRD_PARTY_NOTICES.md /usr/share/doc/podgents-vdesktop/THIRD_PARTY_NOTICES.md
RUN chmod 0755 /usr/local/bin/x11stage /usr/local/bin/vdesktop-entrypoint /usr/local/bin/vdesktop-env

RUN useradd -m -s /bin/bash -u 10001 podgents \
    && mkdir -p /workspace /tmp/podgents-runtime /home/podgents/.agent-desktop \
    && chown -R podgents:podgents /home/podgents /workspace /tmp/podgents-runtime \
    && chmod 0700 /tmp/podgents-runtime /home/podgents/.agent-desktop

USER podgents
WORKDIR /home/podgents

ENV DISPLAY=:99 \
    HOME=/home/podgents \
    XDG_RUNTIME_DIR=/tmp/podgents-runtime \
    AGENT_DESKTOP_HOME=/home/podgents/.agent-desktop \
    AGENT_BROWSER_NAMESPACE=podgents-vdesktop \
    GTK_MODULES=gail:atk-bridge \
    QT_ACCESSIBILITY=1 \
    ACCESSIBILITY_ENABLED=1 \
    VDESKTOP_RESOLUTION=1280x800

EXPOSE 17890
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/vdesktop-entrypoint"]
