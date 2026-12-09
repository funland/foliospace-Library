# Static web assets are architecture-independent; never run npm under QEMU.
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-build
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.22-alpine AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-build /src/web/dist ./web/dist
ARG TARGETOS
ARG TARGETARCH
RUN export CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" && \
    go build -o /out/foliospace-library ./cmd/foliospace-reader && \
    go build -o /out/foliospace-mame-content-registry ./cmd/foliospace-mame-content-registry && \
    go build -o /out/foliospace-rebuild-launch-profiles ./cmd/foliospace-rebuild-launch-profiles && \
    go version -m /out/foliospace-library

FROM alpine:3.20
WORKDIR /app
RUN apk add --no-cache ffmpeg poppler-utils su-exec && addgroup -S foliospace && adduser -S foliospace -G foliospace
COPY --from=go-build /out/foliospace-library /app/foliospace-library
COPY --from=go-build /out/foliospace-mame-content-registry /app/foliospace-mame-content-registry
COPY --from=go-build /out/foliospace-rebuild-launch-profiles /app/foliospace-rebuild-launch-profiles
COPY --from=web-build /src/web/dist /app/web/dist
COPY LICENSE NOTICE licenses/rardecode-v2.LICENSE /app/licenses/
COPY internal/imagecodec/jpegcompat/LICENSE /app/licenses/go-jpeg.LICENSE
COPY scripts/docker-entrypoint.sh /app/docker-entrypoint.sh
RUN mkdir -p /config /library && chown -R foliospace:foliospace /config /app
EXPOSE 8080
ENV FOLIOSPACE_CONFIG_DIR=/config
ENV FOLIOSPACE_LIBRARY_DIR=/library
ENV FOLIOSPACE_ADDR=:8080
ENV FOLIOSPACE_MEMORY_LIMIT_MB=768
ENTRYPOINT ["/app/docker-entrypoint.sh"]
CMD ["/app/foliospace-library"]
