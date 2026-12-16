# AgentSmith-HUB image: builds the backend and frontend from source.
#
# Use compose.dev.yaml to build locally with the same Dockerfile CI publishes.
#
#   docker buildx build --platform linux/amd64,linux/arm64 .
#
# librure is checked in for both architectures under lib/linux/, so the backend
# stage needs a C compiler but no Rust toolchain.

# syntax=docker/dockerfile:1

# ---------------------------------------------------------------- frontend ---
FROM --platform=$BUILDPLATFORM node:20-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# vite's prebuild step copies the user guides into web/public.
COPY docs/agentsmith-hub-guide.md docs/agentsmith-hub-guide-zh.md /src/docs/
RUN npm run build

# ----------------------------------------------------------------- backend ---
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS backend
ARG BUILDARCH
ARG TARGETARCH
ARG GIT_COMMIT=unknown
ARG RELEASE_VERSION

RUN apt-get update \
    && apt-get install -y --no-install-recommends gcc libc6-dev \
    && if [ "$BUILDARCH/$TARGETARCH" = "amd64/arm64" ]; then \
        apt-get install -y --no-install-recommends gcc-aarch64-linux-gnu libc6-dev-arm64-cross; \
    elif [ "$BUILDARCH/$TARGETARCH" = "arm64/amd64" ]; then \
        apt-get install -y --no-install-recommends gcc-x86-64-linux-gnu libc6-dev-amd64-cross; \
    fi \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src/src
COPY src/go.mod src/go.sum ./
RUN go mod download
COPY src/ ./
COPY lib/linux/ /src/lib/linux/
COPY VERSION /src/VERSION

RUN set -eux; \
    version=${RELEASE_VERSION:-$(tr -d '\n\r ' < /src/VERSION)-dev}; \
    build_time=$(date -u '+%Y-%m-%d %H:%M:%S UTC'); \
    case "$BUILDARCH/$TARGETARCH" in \
        amd64/arm64) export CC=aarch64-linux-gnu-gcc ;; \
        arm64/amd64) export CC=x86_64-linux-gnu-gcc GOAMD64=v1 ;; \
        amd64/amd64) export CC=gcc GOAMD64=v1 ;; \
        arm64/arm64) export CC=gcc ;; \
        *) echo "Unsupported build/target architecture: $BUILDARCH/$TARGETARCH" >&2; exit 1 ;; \
    esac; \
    CGO_ENABLED=1 GOOS=linux GOARCH="$TARGETARCH" \
    CGO_LDFLAGS="-L/src/lib/linux/$TARGETARCH -lrure -Wl,-rpath,\$ORIGIN/lib" \
    go build -trimpath \
        -ldflags "-s -w -X 'main.Version=$version' -X 'main.BuildTime=$build_time' -X 'main.GitCommit=$GIT_COMMIT'" \
        -o /out/agentsmith-hub

# ----------------------------------------------------------------- runtime ---
# Debian rather than Alpine: the backend links against glibc and librure needs
# libgcc_s, which the musl image cannot satisfy through libc6-compat.
FROM debian:bookworm-slim
ARG TARGETARCH

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        tzdata \
        nginx \
        curl \
        wget \
        libgcc-s1 \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd -g 1000 agentsmith \
    && useradd -u 1000 -g agentsmith -m -s /bin/bash agentsmith

WORKDIR /opt/agentsmith-hub
COPY --from=backend /out/agentsmith-hub ./agentsmith-hub
COPY --from=backend /src/lib/linux/${TARGETARCH}/ ./lib/
COPY --from=frontend /src/web/dist ./web/
COPY config ./config/
COPY demo/config/ ./demo-config/
COPY docker/nginx.conf /etc/nginx/nginx.conf
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
COPY LICENSE /opt/LICENSE

RUN chmod +x ./agentsmith-hub /usr/local/bin/entrypoint.sh \
    && mkdir -p /tmp/hub_logs /var/log/hub_logs \
        /var/lib/nginx/tmp/client_body \
        /var/lib/nginx/tmp/proxy \
        /var/lib/nginx/tmp/fastcgi \
        /var/lib/nginx/tmp/uwsgi \
        /var/lib/nginx/tmp/scgi \
        /var/log/nginx \
    && chown -R agentsmith:agentsmith /opt/agentsmith-hub /tmp/hub_logs /var/log/hub_logs /var/lib/nginx /var/log/nginx /etc/nginx

ENV HUB_DEPLOYMENT=image \
    CONFIG_ROOT=/opt/agentsmith-hub/config \
    MODE=leader \
    SIMD_ENABLED=false \
    GOEXPERIMENT=greenteagc \
    LD_LIBRARY_PATH=/opt/agentsmith-hub/lib

EXPOSE 8080 80

HEALTHCHECK --interval=5s --timeout=3s --start-period=20s --retries=8 \
    CMD curl -fsS --max-time 2 http://127.0.0.1/ping | grep -qx pong && \
        curl -fsS --max-time 2 -o /dev/null http://127.0.0.1/

USER agentsmith

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
