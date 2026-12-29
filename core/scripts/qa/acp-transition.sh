#!/usr/bin/env bash
# Build the pre-upgrade and current Core with the same black-box test entrypoint.
set -euo pipefail
export GOWORK=off
root=$(mktemp -d)
cid=
cleanup() {
    if [[ -n "$cid" ]]; then docker stop "$cid" >/dev/null; fi
    chmod -R u+w "$root"
    rm -rf "$root"
}
trap cleanup EXIT

previous=e050930f80c56da6a5c7a1c8516d39a025cec416
pkg=internal/apps/balda
mkdir "$root/previous"
git -C .. archive "$previous" | tar -xC "$root/previous"
sed 's|github.com/baldaworks/balda/core/internal/|github.com/baldaworks/balda/internal/|g' "$pkg/acp_transition_test.go" > "$root/previous/$pkg/acp_transition_test.go"
build() {
    echo "Building $(basename "$1")"
    go test -c -race -tags acp_transition,e2e -o "$1" "./$pkg"
}
(cd "$root/previous" && build "$root/previous.test")
build "$root/current.test"

run() {
    echo "$backend $1"
    echo "$1" >"$BALDA_TEST_ACP_DIR/phase"
    local source=$PWD
    if [[ $2 == previous ]]; then source="$root/previous"; fi
    (cd "$source/$pkg" && "$root/$2.test" -test.run '^TestACPTransition$' -test.timeout 90s -test.v)
}
for backend in sqlite postgres; do
    export BALDA_TEST_ACP_DIR="$root/$backend" BALDA_TEST_ACP_PORT=
    mkdir -p "$BALDA_TEST_ACP_DIR/work"
    # A fixed provider command keeps the configured recipe identical on restart.
    ln -s "$root/current.test" "$BALDA_TEST_ACP_DIR/agent"
    if [[ $backend == postgres ]]; then
        cid=$(docker run --rm -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD=balda-test-only postgres:17.6)
        for _ in {1..45}; do
            if docker exec "$cid" pg_isready -q -h 127.0.0.1 -U postgres; then break; fi
            sleep 1
        done
        BALDA_TEST_ACP_PORT=$(docker port "$cid" 5432/tcp | cut -d: -f2)
        test -n "$BALDA_TEST_ACP_PORT"
        docker exec "$cid" createdb -U postgres transition
    fi

    run seed previous
    # Writers are stopped. Save state and the paired key separately.
    cp -a "$BALDA_TEST_ACP_DIR/work" "$BALDA_TEST_ACP_DIR/snapshot"
    mv "$BALDA_TEST_ACP_DIR/snapshot/key" "$BALDA_TEST_ACP_DIR/backup.key"
    if [[ $backend == postgres ]]; then
        docker exec "$cid" pg_dump -U postgres -Fc transition >"$root/snapshot.dump"
    fi
    run upgrade current
    run restart current

    mv "$BALDA_TEST_ACP_DIR/work" "$BALDA_TEST_ACP_DIR/upgraded"
    mv "$BALDA_TEST_ACP_DIR/snapshot" "$BALDA_TEST_ACP_DIR/work"
    mv "$BALDA_TEST_ACP_DIR/backup.key" "$BALDA_TEST_ACP_DIR/work/key"
    if [[ $backend == postgres ]]; then
        docker exec "$cid" dropdb -U postgres transition
        docker exec "$cid" createdb -U postgres transition
        docker exec -i "$cid" pg_restore -U postgres -d transition --exit-on-error <"$root/snapshot.dump"
    fi
    run rollback previous
done
