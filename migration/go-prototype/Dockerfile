# Build from migration/go-prototype. Pin these images by digest for production.
ARG GO_IMAGE=golang:1.25-bookworm
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go hcm-version.txt bootstrap-admin.sql bootstrap-shop.sql ./
COPY console-ui/ console-ui/
COPY mini-ui/ mini-ui/
RUN mkdir -p /out/data && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/hcm .
FROM ${RUNTIME_IMAGE}
COPY --from=build --chown=10001:10001 /out/data /data
COPY --from=build /out/hcm /hcm
USER 10001:10001
ENTRYPOINT ["/hcm"]
CMD ["serve"]
