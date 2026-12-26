# The build stages run on the machine doing the build (BUILDPLATFORM) and cross-compile for the image's platform
# (TARGETARCH), so an arm64 image is built on an amd64 machine without emulation. The dashboard bundle is plain
# JavaScript and the same for every platform.
FROM --platform=$BUILDPLATFORM node:26 AS dashboard

WORKDIR /workspace/dashboard-ui
COPY dashboard-ui/package.json dashboard-ui/pnpm-lock.yaml ./
RUN npm install --global pnpm@10 && pnpm install --frozen-lockfile
COPY dashboard-ui/ ./
RUN pnpm build

# Build the manager binary
FROM --platform=$BUILDPLATFORM golang:1.27 AS builder
ARG TARGETOS
ARG TARGETARCH
# The release the operator is built as (pkg/release). It is how the cluster knows which operator it runs.
ARG VERSION=dev

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# Copy the Go source (relies on .dockerignore to filter)
COPY . .
COPY --from=dashboard /workspace/internal/dashboard/frontend/dist internal/dashboard/frontend/dist

# Build
# TARGETOS and TARGETARCH are the platform the image is built for (docker build --platform linux/arm64), which is the
# platform of the machine building it unless that is said. BuildKit, the default builder of Docker 23 and later and
# of Podman, provides them and BUILDPLATFORM.
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -ldflags "-X github.com/degoke/geass/pkg/release.Version=${VERSION}" -o manager ./cmd/main.go

# The secrets agent that customer servers pull: docker build --target secrets. It has no dashboard and no controllers.
FROM --platform=$BUILDPLATFORM golang:1.27 AS secrets-builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/geass-secrets/ cmd/geass-secrets/
COPY internal/netcheck/ internal/netcheck/
COPY pkg/ pkg/
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w" -o geass-secrets ./cmd/geass-secrets

FROM gcr.io/distroless/static:nonroot AS secrets
LABEL org.opencontainers.image.description="The Geass secrets agent" \
      org.opencontainers.image.licenses="LicenseRef-Proprietary"
COPY --from=secrets-builder /workspace/geass-secrets /geass-secrets
USER 65532:65532
ENTRYPOINT ["/geass-secrets"]

# Use distroless as minimal base image to package the manager binary
# Refer to https://github.com/GoogleContainerTools/distroless for more details
FROM gcr.io/distroless/static:nonroot
# GitHub connects the package it publishes on ghcr.io to the repository named in "source", and the package then follows
# that repository's access. Only management servers pull this image.
LABEL org.opencontainers.image.source="https://github.com/degoke/geass" \
      org.opencontainers.image.description="The Geass operator, with the dashboard" \
      org.opencontainers.image.licenses="LicenseRef-Proprietary"
WORKDIR /
COPY --from=builder /workspace/manager .
USER 65532:65532

ENTRYPOINT ["/manager"]
