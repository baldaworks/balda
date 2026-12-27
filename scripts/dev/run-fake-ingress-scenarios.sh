#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "${SCRIPT_DIR}/../.." && pwd)"

cd "${REPO_ROOT}"

PATTERN='^Test(Telegram(Command|Start)Handler_|Accept|Receiver_|Ingress_)'

exec go test -tags=unit,integration ./internal/apps/balda/handlersfx ./internal/apps/balda/channel/webhook ./internal/apps/balda/webhookapp -run "${PATTERN}" "$@"
