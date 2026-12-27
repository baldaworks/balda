#!/usr/bin/env bash

set -euo pipefail

# Linux CI and WSL. Capture the wrapper separately from the JSON event span.
now() { date -u '+%Y-%m-%dT%H:%M:%S.%NZ'; }
entered=$(now)
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mode="${1:-}"
artifacts_root="${BALDA_CI_TIMING_DIR:-$repo_root/.tmp/ci-timing/$mode}"

case "$mode" in
  local)
    title="Local race"
    if [[ -z ${BALDA_CI_TIMING_DIR:-} ]]; then
      mkdir -p "$repo_root/tmp/test-timing"
      artifacts_root="$(mktemp -d "$repo_root/tmp/test-timing/run.XXXXXX")"
    fi
    read -r -a packages <<<"${PACKAGES:-./...}"
    if (( ${#packages[@]} == 0 )); then
      echo "empty package selection" >&2
      exit 2
    fi
    for pkg in "${packages[@]}"; do
      if [[ $pkg == -* ]]; then
        echo "PACKAGES accepts only Go package paths" >&2
        exit 2
      fi
    done
    command=(go test -json -race -count=1 -timeout=20m "${packages[@]}")
    if [[ -n ${RUN:-} ]]; then command+=(-run "$RUN"); fi
    inventory=(go list "${packages[@]}")
    export BALDA_TEST_TIMING=1
    ;;
  test)
    title="General Go test"
    coverage_file="${BALDA_CI_COVERAGE_FILE:-coverage.out}"
    command=(go test -json -v -race -covermode=atomic -coverprofile="$coverage_file" -timeout=20m ./...)
    inventory=(go list ./...)
    ;;
  test-shard)
    if [[ -z "${BALDA_CI_PACKAGE_FILE:-}" || ! -s "${BALDA_CI_PACKAGE_FILE:-}" ]]; then
      printf 'BALDA_CI_PACKAGE_FILE must identify a non-empty shard file\n' >&2
      exit 2
    fi
    mapfile -t packages <"$BALDA_CI_PACKAGE_FILE"
    title="General Go test shard ${BALDA_CI_SHARD:-unknown}"
    coverage_file="${BALDA_CI_COVERAGE_FILE:-$artifacts_root/coverage.out}"
    command=(go test -json -v -race -covermode=atomic -coverprofile="$coverage_file" -timeout=20m "${packages[@]}")
    inventory=(printf '%s\n' "${packages[@]}")
    ;;
  sqlite)
    title="SQLite integration"
    command=(go test -json -race -tags=integration,sqlite ./internal/apps/balda/state)
    inventory=(go list -tags=integration,sqlite ./internal/apps/balda/state)
    ;;
  *)
    printf 'usage: %s {local|test|test-shard|sqlite}\n' "$0" >&2
    exit 2
    ;;
esac

mkdir -p "$artifacts_root"
raw_json="$artifacts_root/go-test.jsonl"
plain_log="$artifacts_root/test.log"
stderr_log="$artifacts_root/stderr.log"
summary="$artifacts_root/timing.md"
inventory_file="$artifacts_root/inventory.txt"
summary_tool="$artifacts_root/gotestsummary"

cd "$repo_root"
{
  printf 'mode=%s\n' "$mode"
  printf 'command='
  printf '%q ' "${command[@]}"
  printf '\npackages:\n'
  "${inventory[@]}" | LC_ALL=C sort
} >"$inventory_file"

{
  printf 'revision=%s\n' "$(git rev-parse HEAD)"
  if ! git diff --quiet HEAD; then echo 'tracked changes=yes'; fi
  go version
  printf 'cpu=%s\nGOMAXPROCS=%s\n' "$(nproc)" "${GOMAXPROCS:-default}"
  printf 'test filesystem=%s\n' "$(stat -f -c %T "${TMPDIR:-/tmp}")"
  printf 'build cache=retained\n'
  printf 'task entry=%s\nrunner entry=%s\n' "${BALDA_TIMING_ENTRY:-unknown}" "$entered"
} >"$artifacts_root/environment.txt"

# Keep the test command's exit status even if its stream ends mid-record.
build_start=$(now)
go build -o "$summary_tool" ./scripts/ci/gotestsummary
build_end=$(now)
started=$(now)
set +e
"${command[@]}" >"$raw_json" 2> >(tee "$stderr_log" >&2)
status=$?
finished=$(now)
set -e
options=(-title "$title" -output "$summary" -log "$plain_log" -timeline "$artifacts_root/timeline.tsv"
         -started "$started" -finished "$finished" -build-start "$build_start" -build-end "$build_end" -status "$status")
if [[ -n ${BALDA_TIMING_ENTRY:-} ]]; then options+=(-entry "$BALDA_TIMING_ENTRY"); fi
if "$summary_tool" "${options[@]}" <"$raw_json"; then
  if [[ $mode == local ]]; then
    cat "$summary"
    echo "Artifacts: $artifacts_root"
  fi
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    cat "$summary" >>"$GITHUB_STEP_SUMMARY"
  fi
else
  if (( status == 0 )); then status=1; fi
fi
rm -f "$summary_tool"
printf 'go test start=%s\ngo test exit=%s\nstatus=%d\nrunner exit=%s\n' \
  "$started" "$finished" "$status" "$(now)" >>"$artifacts_root/environment.txt"
if (( status != 0 )); then
  printf '%s failed; timing artifacts: %s\n' "$title" "$artifacts_root" >&2
fi
exit "$status"
