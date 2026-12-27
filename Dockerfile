ARG NODE_IMAGE=node:22-alpine@sha256:4e5e4d771c83a7427bf92fa7706b43a3bb0e0374ff2583319a4af2e46e05e694
ARG GO_IMAGE=golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa
ARG RUNTIME_IMAGE=alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web
WORKDIR /app
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY api/admin/openapi.yaml /api/admin/openapi.yaml
COPY web/ ./
RUN npm run gen:types && npm run build

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /app/dist ./web/dist
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -tags console -o /out/godwit ./cmd/godwit

FROM --platform=$BUILDPLATFORM ${RUNTIME_IMAGE} AS rootfs
RUN addgroup -S -g 10001 godwit \
    && adduser -S -D -H -u 10001 -G godwit godwit \
    && mkdir -p /config /data

FROM ${RUNTIME_IMAGE}
COPY --from=rootfs /etc/passwd /etc/group /etc/shadow /etc/
COPY --from=rootfs --chown=10001:10001 /config /config
COPY --from=rootfs --chown=10001:10001 /data /data
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/godwit /usr/local/bin/godwit
COPY LICENSE NOTICE THIRD-PARTY-NOTICES.md /usr/share/licenses/godwit/
USER 10001:10001
WORKDIR /data
VOLUME ["/config", "/data"]
EXPOSE 8317
ENTRYPOINT ["/usr/local/bin/godwit"]
CMD ["serve", "-config", "/config/config.yaml"]
