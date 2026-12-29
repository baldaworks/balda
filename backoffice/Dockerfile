# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS frontend
WORKDIR /src
COPY backoffice/package*.json ./
RUN npm ci --no-audit --no-fund
COPY backoffice/tsconfig.json backoffice/vite.config.ts ./
COPY backoffice/resources resources
RUN npm run types:check && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS backend
WORKDIR /src
COPY api/go.mod api/go.sum ./api/
WORKDIR /src/backoffice
COPY backoffice/go.mod backoffice/go.sum ./
RUN go mod download
COPY api/core/gen /src/api/core/gen
COPY backoffice .
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -o /out/backoffice .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install --no-install-recommends -y ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=backend /out/backoffice /usr/local/bin/backoffice
COPY --chmod=755 backoffice/docker/advanced-init /usr/local/bin/advanced-init
COPY --chmod=755 backoffice/docker/backoffice-simple /usr/local/bin/backoffice-simple
COPY backoffice/public/theme public/theme
COPY --from=frontend /src/public/build public/build
RUN mkdir -p storage && chown 65532:65532 storage
USER 65532:65532
ENV APP_ENV=production APP_DEBUG=false
EXPOSE 8097
ENTRYPOINT ["backoffice"]
CMD ["serve","--host","0.0.0.0","--port","8097"]
