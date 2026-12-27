#!/usr/bin/env bash
# Measures request latency with the Watchtower agent OFF vs ON against the
# compose demo, and fails if the p99 delta exceeds MAX_DELTA_MS.
#
# Requirements: docker (compose v2) and go on PATH. Runs locally only.
#
# Overridables:
#   DURATION=60s      k6 phase duration
#   RATE=1000         arrival rate per second
#   TRAFFIC=health    k6 traffic profile (health keeps the tail free of the
#                     demo's deliberately random slow-report sleeps)
#   METRIC=p(99)      k6 trend statistic compared by benchmarks/compare
#   MAX_DELTA_MS=0.5  allowed increase
#   COMPOSE="docker compose"
set -euo pipefail
cd "$(dirname "$0")/.."

DURATION="${DURATION:-60s}"
RATE="${RATE:-1000}"
TRAFFIC="${TRAFFIC:-health}"
METRIC="${METRIC:-p(99)}"
MAX_DELTA_MS="${MAX_DELTA_MS:-0.5}"
COMPOSE="${COMPOSE:-docker compose}"

RESULTS_DIR="benchmarks/results"
BASELINE="$RESULTS_DIR/overhead-off.json"
CANDIDATE="$RESULTS_DIR/overhead-on.json"
mkdir -p "$RESULTS_DIR"

restore_loadgen() {
  # Put the steady demo load generator back after the benchmark (the default
  # mix is fine even if it was started with another TRAFFIC).
  $COMPOSE up -d loadgen >/dev/null 2>&1 || true
}
trap restore_loadgen EXIT

wait_for_app() {
  local tries=0
  until $COMPOSE exec -T app-nginx wget -q -O /dev/null http://127.0.0.1/health 2>/dev/null; do
    tries=$((tries + 1))
    if [ "$tries" -ge 60 ]; then
      echo "app-nginx did not become ready" >&2
      exit 1
    fi
    sleep 1
  done
}

run_phase() {
  local enabled="$1" out="$2"
  echo "==> NIGHTWATCH_OSS_ENABLED=${enabled}: recreating app + app-nginx"
  NIGHTWATCH_OSS_ENABLED="$enabled" $COMPOSE up -d --force-recreate app app-nginx >/dev/null
  wait_for_app
  # Let the fresh PHP-FPM pool settle before measuring.
  sleep 3
  echo "==> NIGHTWATCH_OSS_ENABLED=${enabled}: k6 ${TRAFFIC} @ ${RATE} RPS for ${DURATION}"
  $COMPOSE run --rm --no-deps loadgen run --quiet \
    --summary-export "/results/$(basename "$out")" \
    -e "TARGET=http://app-nginx" \
    -e "TRAFFIC=${TRAFFIC}" \
    -e "RATE=${RATE}" \
    -e "DURATION=${DURATION}" \
    /scripts/traffic.js
}

# Stop and remove the background load generator: only one k6 process should
# drive the app during the comparison, and its static IP must be free for the
# one-shot `compose run` containers.
$COMPOSE rm -sf loadgen >/dev/null 2>&1 || true
$COMPOSE up -d postgres collector app app-nginx dashboard >/dev/null
tries=0
until $COMPOSE exec -T postgres pg_isready -U watchtower -d watchtower >/dev/null 2>&1; do
  tries=$((tries + 1))
  if [ "$tries" -ge 60 ]; then
    echo "postgres did not become ready" >&2
    exit 1
  fi
  sleep 1
done

run_phase false "$BASELINE"
run_phase true "$CANDIDATE"

echo "==> comparing ${METRIC} of http_req_duration"
go run ./benchmarks/compare \
  -baseline "$BASELINE" \
  -candidate "$CANDIDATE" \
  -metric "$METRIC" \
  -max-delta-ms "$MAX_DELTA_MS"
