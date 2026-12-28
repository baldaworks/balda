#!/usr/bin/env bash
# Only ephemeral containers and synthetic credentials. No host ports.
set -euo pipefail
# Reject stale candidates instead of attributing a previous run to HEAD.
revision=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' balda-transport-qa:candidate)
if [[ "$revision" != "$(git rev-parse HEAD)" ]]; then
    echo "Candidate differs from HEAD. Run qa:transport-images first." >&2
    exit 1
fi
root=$(mktemp -d)
net="balda-rollback-$(basename "$root" | tr . -)"
core="$net-core"
probe="$net-probe"
pg="$net-pg"
cleanup() {
    if [[ $? != 0 ]]; then
        docker logs --tail 20 "$core" 2>&1 || true
        docker logs --tail 8 "$probe" 2>&1 || true
    fi
    docker rm -fv "$core" "$probe" "$pg" >/dev/null 2>&1 || true
    docker network rm "$net" >/dev/null 2>&1 || true
    # Catalog revisions contain intentionally read-only directories.
    chmod -R u+w "$root"
    rm -rf "$root"
}
trap cleanup EXIT
docker network create --internal "$net" >/dev/null
user="$(id -u):$(id -g)"
function start_probe() {
    docker run -d --name "$probe" --network "$net" --network-alias fixture --user "$user" \
        -v "$tree/data:/data" balda-transport-qa:probe serve >/dev/null
    sleep 1
}
function stop_container() {
    docker stop -t 25 "$1" >/dev/null
    [[ $(docker inspect -f '{{.State.ExitCode}}' "$1") == 0 ]]
    docker rm "$1" >/dev/null
}
function run_core() {
    local role=$1
    shift
    docker run --network "$net" --user "$user" -w /work -v "$tree/work:/work" \
        -v "$config:/work/.config/balda/config.yaml:ro" \
        -e BALDA_ZULIP_API_KEY=qa-override -e HOME=/work "$@" "balda-transport-qa:$role" start
}
function start_core() {
    run_core "$1" -d --name "$core" --network-alias core >/dev/null
}
function check_url() {
    docker exec "$probe" /probe probe "$1" "$2"
}
function original_delivery() {
    for _ in {1..40}; do
        if [[ -s "$tree/data/sent" ]]; then break; fi
        sleep 0.5
    done
    docker exec "$probe" /probe sent
}
function database() {
    if [[ "$backend" == postgres ]]; then
        docker exec -i "$pg" psql -X -U postgres -d balda -v ON_ERROR_STOP=1 -Atc "$1"
    else
        python3 - "$tree/work/state/state.db" "$1" <<'PY'
import sqlite3,sys
for row in sqlite3.connect(sys.argv[1]).execute(sys.argv[2]):
    print(*row)
PY
    fi
}

for backend in sqlite postgres; do
    echo "$backend initial installation"
    tree="$root/$backend"
    mkdir -p "$tree/data" "$tree/work/.config/balda"
    touch "$tree/work/.config/balda/config.yaml"
    config="$tree/config.yaml"
    cat >"$config" <<'YAML'
runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: opencode/big-pickle
balda:
  state_dir: state
  provider: balda_agent
  session_memory:
    enabled: true
  security:
    key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
  http:
    listen_addr: "0.0.0.0:8095"
    base_url: https://bots.example.test
    base_path: /balda
  nats:
    embedded: false
    urls: ["nats://fixture:4222"]
  zulip:
    server_url: http://fixture:8080
    bot_email: bot@example.test
    api_key: from-file
    webhook_token: qa-callback
    webhook:
      enabled: true
YAML
    if [[ "$backend" == postgres ]]; then
        docker run -d --network "$net" --network-alias db --name "$pg" -e POSTGRES_PASSWORD=qa-only \
            -e POSTGRES_DB=balda postgres:17.6 >/dev/null
        for _ in {1..45}; do
            if docker exec "$pg" pg_isready -q -h 127.0.0.1 -U postgres; then break; fi
            sleep 1
        done
        docker exec "$pg" pg_isready -q -h 127.0.0.1 -U postgres
        cat >>"$config" <<'YAML'
  database:
    type: postgres
    postgres:
      host: db
      port: 5432
      name: balda
      user: postgres
      password: qa-only
      sslmode: disable
YAML
    fi
    chmod 400 "$config"
    digest=$(sha256sum "$config")
    start_probe
    if [[ "$backend" == sqlite ]]; then
        echo "fresh database without any bot"
        mkdir -p "$root/fresh/.config/balda"
        touch "$root/fresh/.config/balda/config.yaml"
        sed '/^  zulip:/,$d' "$config" >"$root/fresh.yaml"
        fresh=(--network "$net" --user "$user" -w /work -e HOME=/work -v "$root/fresh:/work" -v "$root/fresh.yaml:/work/.config/balda/config.yaml:ro")
        docker run --rm "${fresh[@]}" balda-transport-qa:candidate validate >"$root/validate.log" 2>&1 || { tail -20 "$root/validate.log"; exit 1; }
        printf 'synthetic-only-password\n' | docker run --rm -i "${fresh[@]}" balda-transport-qa:candidate backoffice bootstrap-admin
        docker run -d --name "$core" --network-alias core "${fresh[@]}" balda-transport-qa:candidate start >/dev/null
        check_url webhook 404
        stop_container "$core"
        # Never initialize the old installation with candidate stream metadata.
        stop_container "$probe"
        mv "$tree/data" "$root/fresh-data"
        mkdir "$tree/data"
        start_probe
        python3 - "$root/fresh/state/state.db" <<'PY'
import sqlite3,sys
assert sqlite3.connect(sys.argv[1]).execute('SELECT count(*) FROM balda_integrations').fetchone() == (0,)
PY
    fi
    printf 'synthetic-only-password\n' | docker run --rm -i --network "$net" --user "$user" \
        -w /work -v "$tree/work:/work" -v "$config:/work/.config/balda/config.yaml:ro" \
        -e HOME=/work -e BALDA_ZULIP_API_KEY=qa-override balda-transport-qa:old backoffice bootstrap-admin
    start_core old
    check_url webhook 200
    stop_container "$core"
    docker exec "$probe" /probe queue
    stop_container "$probe"

    echo "$backend stopped snapshot"
    if [[ "$backend" == postgres ]]; then
        docker exec "$pg" pg_dump -U postgres -Fc balda >"$tree/backup.dump"
    fi
    manifest=work/state/session-memory/badger/MANIFEST
    test -s "$tree/$manifest"
    cp -a "$tree" "$root/snapshot"
    start_probe
    start_core candidate
    check_url webhook 200
    original_delivery
    query="SELECT integration_id FROM balda_integrations WHERE channel_type='zulip'"
    id=$(database "$query")
    [[ $id =~ ^[a-f0-9-]{36}$ ]]
    check_url "$id" 200
    check_url webhook 404
    stop_container "$core"
    echo "$backend candidate restart"
    start_core candidate
    check_url "$id" 200
    check_url webhook 404
    [[ $(database "$query") == "$id" ]]
    stop_container "$core"
    original_delivery
    stop_container "$probe"
    [[ $(sha256sum "$config") == "$digest" ]]

    echo "$backend old release restore"
    mv "$tree" "$root/updated-$backend"
    mv "$root/snapshot" "$tree"
    test -s "$tree/$manifest"
    if [[ "$backend" == postgres ]]; then
        docker exec "$pg" dropdb -U postgres balda
        docker exec "$pg" createdb -U postgres balda
        docker exec -i "$pg" pg_restore --exit-on-error -U postgres -d balda <"$tree/backup.dump"
    fi
    start_probe
    start_core old
    check_url webhook 200
    check_url "$id" 404
    original_delivery
    stop_container "$core"
    docker exec "$probe" /probe sent
    stop_container "$probe"
    echo "$backend restored the original callback and exactly one queued report for user 42"
done
