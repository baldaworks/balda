# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS builder
WORKDIR /src
COPY api/go.mod api/go.sum ./api/
WORKDIR /src/gateway
COPY gateway/go.mod gateway/go.sum ./
RUN go mod download
COPY api/ingress /src/api/ingress
COPY api/webhook /src/api/webhook
COPY gateway .
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -o /out/gateway ./cmd/gateway

FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=builder /out/gateway /usr/local/bin/gateway
USER 65532:65532
ENV BALDA_GATEWAY_LISTEN_ADDR=0.0.0.0:8098
EXPOSE 8098
ENTRYPOINT ["/usr/local/bin/gateway"]
