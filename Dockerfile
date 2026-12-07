# PodGents control-plane image (hosted and self-hosted share one build).
#
# The same image serves the web bundle and the REST/SSE API, so the browser and the
# control plane are same-origin and need no CORS setup. Build:
#   docker build -t podgents/podgents:0.1.0.0 .
#
# Three stages: web bundle -> static Go binaries -> minimal runtime. Every Go module
# builds with CGO_ENABLED=0; the runtime image only carries the binaries, the web
# bundle, root certificates and timezone data.

# 1) Web bundle: build platform-independent static assets on the host architecture to avoid emulation.
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN cd web && npm ci --no-audit --no-fund
COPY contracts/ ./contracts/
COPY web/ ./web/
COPY THIRD_PARTY_NOTICES.md ./
RUN cd web && npm run build

# 2) Go build: cross-compile static binaries on the host architecture with CGO disabled.
FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine AS build
ARG TARGETOS
ARG TARGETARCH
# Component versions override versions.env when the image is built outside the release script.
ARG CONTROLPLANE_VERSION=
ARG DAEMON_VERSION=
ARG COMMIT=unknown
# Module proxy override for build hosts that cannot reach proxy.golang.org.
ARG GOPROXY=
WORKDIR /src
COPY contracts/go/ ./contracts/go/
COPY server/ ./server/
COPY daemon/ ./daemon/
COPY cli/ ./cli/
COPY versions.env ./versions.env
ENV CGO_ENABLED=0 GOFLAGS=-trimpath GOTOOLCHAIN=local
# versions.env is the fallback so an image built without build args still carries the release
# versions instead of "dev".
RUN product=$(sed -n 's/^PRODUCT_VERSION=//p' versions.env); \
    controlplane_version="${CONTROLPLANE_VERSION:-${product}.$(sed -n 's/^CONTROLPLANE_REV=//p' versions.env)}"; \
    daemon_version="${DAEMON_VERSION:-${product}.$(sed -n 's/^DAEMON_REV=//p' versions.env)}"; \
    [ -z "${GOPROXY}" ] || export GOPROXY; \
    export GOOS="${TARGETOS:-$(go env GOHOSTOS)}" GOARCH="${TARGETARCH:-$(go env GOHOSTARCH)}"; \
    (cd server && go build -ldflags "-s -w -X main.version=${controlplane_version} -X main.commit=${COMMIT}" -o /out/podgents-controlplane ./cmd/podgents-controlplane) && \
    (cd daemon && go build -ldflags "-s -w -X main.version=${daemon_version} -X main.commit=${COMMIT}" -o /out/podgents-daemon ./cmd/podgents-daemon) && \
    (cd cli && go build -ldflags "-s -w -X main.version=${daemon_version} -X main.commit=${COMMIT}" -o /out/podgents ./cmd/podgents)

# 3) Runtime: non-root account; /data holds workspace files and instance data as a volume.
#
# The image also carries the official runtime: the bundled Pi client that Agents run on when they
# do not use a user-connected machine. `versions.env` pins the single bundled version shared by
# both the server image and the desktop app.
FROM node:22-alpine
COPY versions.env /tmp/versions.env
RUN pi_version="$(sed -n 's/^PI_VERSION=//p' /tmp/versions.env)" \
    && test -n "${pi_version}" \
    && apk add --no-cache ca-certificates tzdata git bash ripgrep \
    && npm install -g --ignore-scripts "@earendil-works/pi-coding-agent@${pi_version}" \
    && rm -rf "$(npm root -g)/@earendil-works/pi-coding-agent/examples" \
    && npm cache clean --force \
    && rm -f /tmp/versions.env \
    && addgroup -S -g 10001 podgents \
    && adduser -S -u 10001 -G podgents podgents
WORKDIR /app
COPY LICENSE NOTICE THIRD_PARTY_NOTICES.md /app/
COPY --from=build /out/podgents-controlplane /app/podgents-controlplane
COPY --from=build /out/podgents-daemon /app/podgents-daemon
COPY --from=build /out/podgents /app/podgents
COPY --from=web /src/web/dist /app/web
COPY deploy/self-hosted/controlplane.yaml /app/controlplane.yaml
# Empty named volumes inherit the image directory owner so first start can write files.
RUN mkdir -p /data/files && chown -R 10001:10001 /data
USER 10001:10001
ENV PODGENTS_CONFIG=/app/controlplane.yaml \
    PODGENTS_FILES_DIR=/data/files \
    PODGENTS_HTTP_WEB_DIR=/app/web
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/app/podgents-controlplane"]
CMD ["serve", "-config", "/app/controlplane.yaml"]
