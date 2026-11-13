# syntax=docker/dockerfile:1
# Base images are pinned to the index digests confirmed in TASK-001 H0.
FROM --platform=$BUILDPLATFORM golang:1.27.4-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea AS build
ARG TARGETOS TARGETARCH
ARG GIT_SHA
# GOTOOLCHAIN=local keeps the builder from downloading another toolchain, so
# the build version is the builder image's go1.27.4 (ADR-010 D1).
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.* ./
COPY cmd/ cmd/
COPY internal/ internal/
# GIT_SHA must be exactly 40 hex characters. This blocks both an image without
# a SHA and a build-arg carrying something else (ADR-010 D5).
RUN go version \
 && printf '%s' "$GIT_SHA" | grep -Eq '^[0-9a-f]{40}$' \
 && V="sha-$(printf '%s' "$GIT_SHA" | cut -c1-7)" \
 && LDF="-s -w -X github.com/leeon3345/k3s-ha-observer/internal/buildinfo.Version=$V -X github.com/leeon3345/k3s-ha-observer/internal/buildinfo.GitSHA=$GIT_SHA" \
 && GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "$LDF" -o /out/agent ./cmd/agent \
 && GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "$LDF" -o /out/hub ./cmd/hub

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/agent /out/hub /usr/local/bin/
# No ENTRYPOINT: the Manifest picks the binary with command: [agent] or [hub]
# (ADR-001 D2). distroless has /usr/local/bin on PATH.
USER nonroot:nonroot
