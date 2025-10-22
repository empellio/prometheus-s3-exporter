# Multi-stage build for prometheus-s3-exporter
FROM --platform=$BUILDPLATFORM golang:1.21-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
WORKDIR /src
COPY go.mod .
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /out/prometheus-s3-exporter .

FROM gcr.io/distroless/base-debian12:nonroot
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
LABEL org.opencontainers.image.title="prometheus-s3-exporter" \
      org.opencontainers.image.description="Prometheus exporter for S3-compatible storage" \
      org.opencontainers.image.url="https://github.com/${REPO}" \
      org.opencontainers.image.source="https://github.com/${REPO}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${DATE}"
WORKDIR /
COPY --from=build /out/prometheus-s3-exporter /prometheus-s3-exporter
USER nonroot:nonroot
EXPOSE 9877
ENTRYPOINT ["/prometheus-s3-exporter"]
CMD ["-config","/config/config.toml"]
