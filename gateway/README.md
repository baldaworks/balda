# Balda Gateway

Gateway takes public webhook requests and messenger callbacks on its own HTTP
socket. Core runs the agents, polling, WebSocket clients and outbound delivery.
Backoffice continues to use the internal Core API.

## Connect an existing installation

Simple runs without Gateway. Leave all three Gateway variables unset in Simple.
An existing non-Simple Core keeps its shared listener until you configure
the bridge. Setting any bridge variable opts in and incomplete configuration
fails startup.

1. Prepare a private JetStream account for this installation with persistent
   storage and `max_payload: 4194304`. Use TLS across hosts. The JSON envelope
   includes base64 for the original HTTP body (up to 1 MiB).
2. Provision distinct NATS credentials for the two processes. Core creates
   stream `BALDA_GATEWAY_HTTP` and durable consumer `core`. Give Gateway
   publish access to `balda.gateway.in.v1` and subscribe access to
   `_INBOX.baldaGateway.>` for publish acknowledgements and `balda.gateway.reply.v1.*`
   for results. Gateway needs no stream administration, KV or actor subjects.
   Use a separate account per installation to isolate these names.
   For existing deployments, upgrade the Gateway binary before narrowing
   the old `_INBOX.>` subscription in the broker permissions. Restart the
   broker and verify `/readyz`. Restore the previous permissions before
   reverting to an older Gateway.
3. Generate a dedicated bridge secret once with `openssl rand -hex 32` and
   mount the same file read-only into both processes. Keep it out of Git and
   logs. Use a separate key from the Core application key. Arrange file
   ownership for UID 65532 in the Gateway container.
4. Set the following variables in both processes with the paths visible to
   that process. Use the existing Core HTTP base path, including an empty
   value for the origin root.

| Variable | Value |
|---|---|
| `BALDA_GATEWAY_NATS_URL` | Private NATS URL, for example `tls://broker.internal:4222` |
| `BALDA_GATEWAY_NATS_CREDS` | Path to this process's NATS credentials file |
| `BALDA_GATEWAY_KEY_FILE` | Path to the shared 64-hex-character key |
| `BALDA_HTTP_BASE_PATH` | Deployment prefix such as `/balda` |

Gateway uses its own NATS connection. These settings do not migrate existing
Core actor streams. Core must reach the broker when starting the bridge.
For local testing without NATS authentication omit the credentials variable.

Build from the repository root with `task gateway:build` and run
`gateway/bin/gateway`. The local bind defaults to `127.0.0.1:8098`.
Override it with `BALDA_GATEWAY_LISTEN_ADDR`. For Docker use
`task gateway:image` and the [Compose file](../deploy/gateway/compose.yaml)
with paths to the Gateway credentials and shared key on the host.

Start Core, start Gateway and check `GET /readyz` for HTTP 204. It checks a
round trip through the Core consumer. `GET /livez` only checks the HTTP
process. Both probes are independent of the deployment prefix. Keep them
private. Use a TLS reverse proxy for public routes. Route the prefixes
`/webhooks/`, `/gateway/` and `/api/v1/webhooks/` to Gateway, preserving
the deployment prefix, request headers, query and exact body. Keep
`/api/core/v1` on the private Core listener and browser OAuth on Core.

## REST v1

See [OpenAPI](../api/ingress/openapi.yaml). Submit to
`POST /api/v1/webhooks/{name}` with the original webhook credential.
Managed routes use `X-Balda-Webhook-Secret`. Configuration-defined routes
retain their own auth policy. Review anonymous routes before exposing them.
The existing `POST /webhooks/{name}` uses the same durable admission.
Use the same deduplication key for retries, including after an unknown
outcome. With request-ID deduplication set a stable `X-Request-Id`.

Read `GET /api/v1/webhooks/{name}/jobs/{job_id}` with the existing
administrator service account bearer token. The response contains only
`job_id`, `requested`, `state` and `delivery_state`. Do not distribute
administrator tokens to webhook senders.

JetStream stores authenticated encrypted envelopes for up to one minute.
Core checks route credentials before Gateway reads the webhook body and
checks the route revision again on admission. Provider signature checks
run in the existing Core adapters. The caller waits for a correlated
reply for up to 12 seconds. A broker acknowledgement alone is never a
successful HTTP result. If Core is unavailable readiness fails and a
timed-out delivery may require reconciliation.

To roll back, drain incoming traffic, stop Gateway, unset all three bridge
variables in Core and restart Core before routing callbacks back. Keep
existing SQL and JetStream volumes. Do not run duplicate polling workers.
