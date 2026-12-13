FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/server/ ./cmd/server/
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags='-s -w' -o /ov-release ./cmd/server && mkdir -m 0700 /db

FROM scratch
ARG REVISION=local
LABEL org.opencontainers.image.revision=$REVISION org.opencontainers.image.licenses=MIT \
      org.opencontainers.image.source="https://github.com/Oveln/ov-release"
COPY --from=backend /ov-release /ov-release
COPY --from=backend --chown=65532:65532 /db /data/db
COPY --from=frontend /src/web/dist /web/dist
ENV LISTEN_ADDR=:8080 DATABASE_PATH=/data/db/release.db COOKIE_SECURE=true
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/ov-release"]
