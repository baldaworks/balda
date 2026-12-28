# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS frontend
WORKDIR /src
COPY package*.json ./
RUN npm ci --no-audit --no-fund
COPY tsconfig.json vite.config.ts ./
COPY resources resources
RUN npm run types:check && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -o /out/backoffice .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install --no-install-recommends -y ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=backend /out/backoffice /usr/local/bin/backoffice
COPY --chmod=755 docker/backoffice-simple /usr/local/bin/backoffice-simple
COPY public/theme public/theme
COPY --from=frontend /src/public/build public/build
RUN mkdir -p storage && chown 65532:65532 storage
USER 65532:65532
ENV APP_ENV=production APP_DEBUG=false
EXPOSE 8097
ENTRYPOINT ["backoffice"]
CMD ["serve","--host","0.0.0.0","--port","8097"]
