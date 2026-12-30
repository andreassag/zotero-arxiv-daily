#!/usr/bin/env bash
set -euo pipefail

# Reusable Linux cgroup benchmark runner for Scaleway Serverless Container sizing.
#
# Environment overrides:
#   BENCH_WORKLOADS="typical:300:500:0 stress:1500:2000:500"  (name:zotero:biorxiv:arxiv)
#   BENCH_TIERS="128m:0.07:100MiB 256m:0.14:210MiB 512m:0.28:430MiB"  (ram:cpus:gomemlimit)
#   BENCH_EMBED_DIMS=3072
#   BENCH_MAX_PAPERS=100

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$REPO_ROOT"

BENCH_WORKLOADS="${BENCH_WORKLOADS:-typical:300:500:0 stress:1500:2000:500}"
BENCH_TIERS="${BENCH_TIERS:-128m:0.07:100MiB 256m:0.14:210MiB 512m:0.28:430MiB}"
BENCH_EMBED_DIMS="${BENCH_EMBED_DIMS:-3072}"
BENCH_MAX_PAPERS="${BENCH_MAX_PAPERS:-100}"

PROD_IMAGE="zotero-arxiv-daily:prod-bench-check"
BENCH_IMAGE="zotero-arxiv-daily:bench"
MOCK_BIN="$(mktemp /tmp/zotero-bench-mock-XXXXXX)"
MOCK_PID=""
ACTIVE_CID=""

cleanup() {
  if [[ -n "$ACTIVE_CID" ]]; then
    docker rm -f "$ACTIVE_CID" >/dev/null 2>&1 || true
  fi
  if [[ -n "$MOCK_PID" ]]; then
    kill "$MOCK_PID" >/dev/null 2>&1 || true
    wait "$MOCK_PID" >/dev/null 2>&1 || true
  fi
  rm -f "$MOCK_BIN"
}
trap cleanup EXIT

find_free_port() {
  python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'
}

find_cgroup_dir() {
  local cid="$1"
  local candidates=(
    "/sys/fs/cgroup/system.slice/docker-${cid}.scope"
    "/sys/fs/cgroup/docker/${cid}"
  )
  for d in "${candidates[@]}"; do
    if [[ -d "$d" ]]; then
      echo "$d"
      return 0
    fi
  done
  local pid
  pid="$(docker inspect --format '{{.State.Pid}}' "$cid" 2>/dev/null || echo "")"
  if [[ -n "$pid" && "$pid" != "0" && -r "/proc/${pid}/cgroup" ]]; then
    local rel
    rel="$(awk -F: '$1=="0"{print $3}' "/proc/${pid}/cgroup")"
    if [[ -n "$rel" && -d "/sys/fs/cgroup${rel}" ]]; then
      echo "/sys/fs/cgroup${rel}"
      return 0
    fi
  fi
  return 1
}

read_mem_peak_mib() {
  local cgdir="$1"
  if [[ -n "$cgdir" && -r "${cgdir}/memory.peak" ]]; then
    awk '{printf "%.2f", $1/1048576}' "${cgdir}/memory.peak"
  elif [[ -n "$cgdir" && -r "${cgdir}/memory.current" ]]; then
    awk '{printf "%.2f", $1/1048576}' "${cgdir}/memory.current"
  else
    echo "n/a"
  fi
}

read_cpu_stat() {
  local cgdir="$1"
  if [[ -n "$cgdir" && -r "${cgdir}/cpu.stat" ]]; then
    awk '
      $1=="usage_usec" {u=$2}
      $1=="nr_throttled" {nt=$2}
      $1=="throttled_usec" {tu=$2}
      END {printf "%.1f|%d|%.1f", u/1000, nt+0, tu/1000}
    ' "${cgdir}/cpu.stat"
  else
    echo "n/a|n/a|n/a"
  fi
}

read_emails_received() {
  local port="$1"
  curl -fsS "http://127.0.0.1:${port}/stats" 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin).get("emails_received", 0))' 2>/dev/null || echo "0"
}

echo "==> Building production scratch image (${PROD_IMAGE})..."
docker build -q -t "$PROD_IMAGE" . >/dev/null
PROD_IMG_BYTES="$(docker image inspect "$PROD_IMAGE" --format '{{.Size}}')"
PROD_IMG_MIB="$(awk -v b="$PROD_IMG_BYTES" 'BEGIN{printf "%.2f", b/1048576}')"

BIN_TMP="$(mktemp /tmp/zotero-prod-bin-XXXXXX)"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$BIN_TMP" ./go/cmd/zotero-arxiv-daily
BIN_BYTES="$(stat -c%s "$BIN_TMP")"
BIN_MIB="$(awk -v b="$BIN_BYTES" 'BEGIN{printf "%.2f", b/1048576}')"
rm -f "$BIN_TMP"

echo "    Production image size : ${PROD_IMG_MIB} MiB (${PROD_IMG_BYTES} bytes)"
echo "    Stripped binary size  : ${BIN_MIB} MiB (${BIN_BYTES} bytes)"

echo "==> Building benchmark scratch image (${BENCH_IMAGE}, -tags bench)..."
docker build -q --build-arg BUILD_TAGS=bench -t "$BENCH_IMAGE" . >/dev/null

echo "==> Building local mock server..."
go build -o "$MOCK_BIN" ./scripts/bench/mockserver

echo ""
echo "| Workload | Scaleway Tier (RAM / vCPU) | GOMEMLIMIT | Status | Email Sent | Cold Start (ms) | Run Wall (ms) | Peak RAM (MiB) | CPU Used (ms) | Throttled (# / ms) | SIGTERM Exit |"
echo "| :--- | :--- | :--- | :--- | :---: | ---: | ---: | ---: | ---: | ---: | :---: |"

for workload in $BENCH_WORKLOADS; do
  IFS=: read -r wname zcount bcount acount <<< "$workload"
  http_port="$(find_free_port)"
  smtp_port="$(find_free_port)"

  sources="biorxiv"
  arxiv_env=()
  if [[ "$acount" -gt 0 ]]; then
    sources="biorxiv,arxiv"
    arxiv_env=(-e "ARXIV_CATEGORIES=cs.AI")
  fi

  "$MOCK_BIN" \
    -http-addr="127.0.0.1:${http_port}" \
    -smtp-addr="127.0.0.1:${smtp_port}" \
    -zotero-items="$zcount" \
    -biorxiv-papers="$bcount" \
    -arxiv-papers="$acount" \
    -embed-dims="$BENCH_EMBED_DIMS" \
    >/dev/null 2>&1 &
  MOCK_PID=$!

  # Wait for mock server readiness
  for _ in $(seq 1 50); do
    if curl -fsS "http://127.0.0.1:${http_port}/stats" >/dev/null 2>&1; then
      break
    fi
    sleep 0.05
  done

  for tier in $BENCH_TIERS; do
    IFS=: read -r ram cpus gomemlimit <<< "$tier"
    app_port="$(find_free_port)"
    before_emails="$(read_emails_received "$http_port")"

    t_start_ns="$(date +%s%N)"
    ACTIVE_CID="$(docker run -d \
      --network=host \
      --memory="$ram" \
      --memory-swap="$ram" \
      --cpus="$cpus" \
      -e "GOMEMLIMIT=${gomemlimit}" \
      -e "GOMAXPROCS=1" \
      -e "BENCH_MOCK_BASE_URL=http://127.0.0.1:${http_port}" \
      -e "ZOTERO_ID=12345" \
      -e "ZOTERO_KEY=bench-key" \
      -e "LLM_API_KEY=bench-llm" \
      -e "SMTP_SERVER=127.0.0.1" \
      -e "SMTP_PORT=${smtp_port}" \
      -e "SMTP_SENDER=digest@bench.local" \
      -e "SMTP_RECEIVER=you@bench.local" \
      -e "SOURCES=${sources}" \
      -e "BIORXIV_CATEGORIES=bioinformatics,genomics,synthetic biology,microbiology" \
      "${arxiv_env[@]}" \
      -e "MAX_PAPER_NUM=${BENCH_MAX_PAPERS}" \
      -e "LLM_RPM=0" \
      -e "LLM_TPM=0" \
      -e "LLM_RPD=20" \
      -e "EMBEDDING_RPM=0" \
      -e "EMBEDDING_TPM=0" \
      -e "EMBEDDING_RPD=0" \
      -e "PORT=${app_port}" \
      -e "LOG_LEVEL=warn" \
      "$BENCH_IMAGE")"

    # Measure cold start until /healthz responds 200
    cold_ms="timeout"
    for _ in $(seq 1 200); do
      if curl -fsS "http://127.0.0.1:${app_port}/healthz" >/dev/null 2>&1; then
        t_ready_ns="$(date +%s%N)"
        cold_ms="$(awk -v a="$t_start_ns" -v b="$t_ready_ns" 'BEGIN{printf "%.1f", (b-a)/1e6}')"
        break
      fi
      sleep 0.02
    done

    cgdir="$(find_cgroup_dir "$ACTIVE_CID" || true)"

    t_run_start="$(date +%s%N)"
    http_code="$(curl -sS -o /tmp/zotero-bench-resp.json -w '%{http_code}' -X POST "http://127.0.0.1:${app_port}/" --max-time 300 || echo "000")"
    t_run_end="$(date +%s%N)"
    run_ms="$(awk -v a="$t_run_start" -v b="$t_run_end" 'BEGIN{printf "%.1f", (b-a)/1e6}')"
    rm -f /tmp/zotero-bench-resp.json

    oom="$(docker inspect --format '{{.State.OOMKilled}}' "$ACTIVE_CID" 2>/dev/null || echo "false")"
    peak_mib="$(read_mem_peak_mib "$cgdir")"
    cpu_raw="$(read_cpu_stat "$cgdir")"
    IFS='|' read -r cpu_ms nr_th th_ms <<< "$cpu_raw"

    docker stop -t 10 "$ACTIVE_CID" >/dev/null 2>&1 || true
    exit_code="$(docker inspect --format '{{.State.ExitCode}}' "$ACTIVE_CID" 2>/dev/null || echo "?")"
    docker rm -f "$ACTIVE_CID" >/dev/null 2>&1 || true
    ACTIVE_CID=""

    status="OK (HTTP ${http_code})"
    if [[ "$oom" == "true" ]]; then
      status="OOM KILLED"
    elif [[ "$http_code" != "200" ]]; then
      status="FAIL (HTTP ${http_code})"
    fi

    after_emails="$(read_emails_received "$http_port")"
    email_sent="no"
    if [[ "$after_emails" -gt "$before_emails" ]]; then
      email_sent="yes"
    fi

    mvcpu="$(awk -v c="$cpus" 'BEGIN{printf "%.0f mvCPU", c*1000}')"
    echo "| ${wname} (${zcount}z/${bcount}b/${acount}a) | ${ram} / ${mvcpu} | \`${gomemlimit}\` | ${status} | ${email_sent} | ${cold_ms} | ${run_ms} | ${peak_mib} | ${cpu_ms} | ${nr_th} / ${th_ms} | ${exit_code} |"
  done

  kill "$MOCK_PID" >/dev/null 2>&1 || true
  wait "$MOCK_PID" >/dev/null 2>&1 || true
  MOCK_PID=""
done
