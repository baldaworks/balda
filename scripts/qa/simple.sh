#!/bin/sh
set -eu
export SIMPLE_PORT=0
project="balda-simple-$(date +%s)-$$"
compose() {
    docker compose -p "$project" -f compose.simple.yaml "$@"
}
cleanup() {
    compose down -v >/dev/null
}
trap cleanup EXIT
check() {
    if ! compose up -d --wait --wait-timeout 90; then
        compose logs --tail 10
        exit 1
    fi
    probe
}
probe() {
    address=$(compose port core 8097)
    case "$address" in 127.0.0.1:*) ;; *) exit 1 ;; esac
    curl -fsS --retry 10 --retry-connrefused --retry-delay 1 \
        "http://localhost:${address##*:}/login" -o /dev/null
    for attempt in $(seq 1 15); do
        if compose exec -T core /usr/local/bin/balda simple-health; then break; fi
        sleep 1
    done
    compose exec -T core /usr/local/bin/balda simple-health
    compose exec -T backoffice sh -ec 'test -s /app/storage/simple/app.key'
}
compose config -q
check
core=$(compose ps -q core)
curl -fsS -o /dev/null -H 'Host: localhost:8097' "http://${address}/setup"
if compose exec -T core /usr/local/bin/balda setup-link >/dev/null 2>&1; then
    echo "Expected non-interactive link issuance to fail" >&2
    exit 1
fi
link=$(docker exec -t "$core" /usr/local/bin/balda setup-link) || {
    echo "Setup link issuance failed"
    exit 1
}
link=$(printf '%s' "$link" | tr -d '\r')
printf '%s\n' "$link" | grep -Eq '^http://localhost:8097/setup#token=[A-Za-z0-9_-]{43}$' || {
    echo "Invalid setup link format"
    exit 1
}
code=$(docker exec -t "$core" /usr/local/bin/balda setup-code | tr -d '\r')
printf '%s\n' "$code" | grep -Eq '^[A-Za-z0-9_-]{43}$'
test "$code" != "${link##*=}"
logs=$(compose logs)
case "$logs" in *"$code"*|*"${link##*=}"*) echo "Setup credential in logs" >&2; exit 1 ;; esac
unset link code logs
before=$(compose exec -T backoffice sha256sum /identity/core /identity/backoffice)
compose restart backoffice
probe
compose restart core
probe
compose down
check
test "$before" = "$(compose exec -T backoffice sha256sum /identity/core /identity/backoffice)"
compose stop backoffice
compose run --rm --no-deps --entrypoint sh backoffice -ec '
    echo mismatched > /app/storage/simple/core
    if timeout 5 backoffice-simple; then exit 1; else test "$?" = 1; fi'
compose down
docker volume rm "${project}_core" >/dev/null
if timeout 15 docker compose -p "$project" -f compose.simple.yaml run --rm --no-deps core start 2>&1 |
    grep -q 'missing Quickstart state'; then
    echo "Lost Core volume rejected"
else
    echo "Expected explicit rejection of a lost Core volume" >&2
    exit 1
fi
