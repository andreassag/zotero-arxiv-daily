#!/usr/bin/env bash
set -euo pipefail

# Reusable unprivileged Linux cgroup v2 benchmark runner for Scaleway Serverless Container sizing.
# Uses `systemd-run --user --scope` (no Docker daemon access required) and falls back to
# `/usr/bin/time -v` if transient user scopes are unavailable.
#
# Environment overrides:
#   BENCH_WORKLOADS="typical:300:500:0 stress:1500:2000:500"  (name:zotero:biorxiv:arxiv)
#   BENCH_TIERS="128M:7:96MiB 256M:14:200MiB 512M:28:420MiB"  (ram:cpu_quota_pct:gomemlimit)
#   BENCH_EMBED_DIMS=3072
#   BENCH_MAX_PAPERS=100

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$REPO_ROOT"

BENCH_WORKLOADS="${BENCH_WORKLOADS:-typical:300:500:0 stress:1500:2000:500}"
BENCH_TIERS="${BENCH_TIERS:-128M:7:96MiB 256M:14:200MiB 512M:28:420MiB}"
BENCH_EMBED_DIMS="${BENCH_EMBED_DIMS:-3072}"
BENCH_MAX_PAPERS="${BENCH_MAX_PAPERS:-100}"

PROD_BIN="$(mktemp /tmp/zotero-prod-bin-XXXXXX)"
BENCH_BIN="$(mktemp /tmp/zotero-bench-bin-XXXXXX)"
MOCK_BIN="$(mktemp /tmp/zotero-bench-mock-XXXXXX)"
TIME_OUT="$(mktemp /tmp/zotero-bench-time-XXXXXX)"
RESP_OUT="$(mktemp /tmp/zotero-bench-resp-XXXXXX)"
APP_LOG="$(mktemp /tmp/zotero-bench-log-XXXXXX)"
MOCK_PID=""
APP_PID=""

cleanup() {
  if [[ -n "$APP_PID" ]]; then
    kill "$APP_PID" >/dev/null 2>&1 || true
    wait "$APP_PID" >/dev/null 2>&1 || true
  fi
  if [[ -n "$MOCK_PID" ]]; then
    kill "$MOCK_PID" >/dev/null 2>&1 || true
    wait "$MOCK_PID" >/dev/null 2>&1 || true
  fi
  rm -f "$PROD_BIN" "$BENCH_BIN" "$MOCK_BIN" "$TIME_OUT" "$RESP_OUT" "$APP_LOG"
}
trap cleanup EXIT

find_free_port() {
  python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'
}

HAS_SYSTEMD_SCOPE=0
if command -v systemd-run >/dev/null 2>&1 && systemd-run --user --scope -p MemoryMax=128M -p MemorySwapMax=0 -p CPUQuota=7% true >/dev/null 2>&1; then
  HAS_SYSTEMD_SCOPE=1
fi

HAS_GNU_TIME=0
if [[ -x /usr/bin/time ]] && /usr/bin/time -v true >/dev/null 2>&1; then
  HAS_GNU_TIME=1
fi

find_cgroup_dir() {
  local unit="$1"
  local pid="$2"
  local uid
  uid="$(id -u)"
  local candidate="/sys/fs/cgroup/user.slice/user-${uid}.slice/user@${uid}.service/app.slice/${unit}.scope"
  if [[ -d "$candidate" ]]; then
    echo "$candidate"
    return 0
  fi
  if [[ -n "$pid" && -r "/proc/${pid}/cgroup" ]]; then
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

echo "==> Building production static linux/amd64 binary..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$PROD_BIN" ./go/cmd/zotero-arxiv-daily
BIN_BYTES="$(stat -c%s "$PROD_BIN")"
BIN_MIB="$(awk -v b="$BIN_BYTES" 'BEGIN{printf "%.2f", b/1048576}')"
echo "    Stripped production binary size : ${BIN_MIB} MiB (${BIN_BYTES} bytes)"

echo "==> Building benchmark static linux/amd64 binary (-tags bench)..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags bench -trimpath -ldflags="-s -w" -o "$BENCH_BIN" ./go/cmd/zotero-arxiv-daily

echo "==> Building local mock server..."
go build -o "$MOCK_BIN" ./scripts/bench/mockserver

if [[ "$HAS_SYSTEMD_SCOPE" -eq 1 ]]; then
  echo "==> Cgroup v2 enforcement: systemd-run --user --scope (MemoryMax, MemorySwapMax=0, CPUQuota)"
else
  echo "==> Cgroup v2 enforcement: unavailable (measuring with /usr/bin/time -v only)"
fi

echo ""
echo "| Workload | Scaleway Tier (RAM / vCPU) | GOMEMLIMIT | Status | Email Sent | Cold Start (ms) | Run Wall (ms) | cgroup Peak (MiB) | RSS Peak (MiB) | CPU Used (ms) | Throttled (# / ms) | SIGTERM Exit |"
echo "| :--- | :--- | :--- | :--- | :---: | ---: | ---: | ---: | ---: | ---: | ---: | :---: |"

for workload in $BENCH_WORKLOADS; do
  IFS=: read -r wname zcount bcount acount <<< "$workload"
  http_port="$(find_free_port)"
  smtp_port="$(find_free_port)"

  sources="biorxiv"
  arxiv_cat=""
  if [[ "$acount" -gt 0 ]]; then
    sources="biorxiv,arxiv"
    arxiv_cat="cs.AI"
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

  for _ in $(seq 1 50); do
    if curl -fsS "http://127.0.0.1:${http_port}/stats" >/dev/null 2>&1; then
      break
    fi
    sleep 0.05
  done

  for tier in $BENCH_TIERS; do
    IFS=: read -r ram cpu_pct gomemlimit <<< "$tier"
    app_port="$(find_free_port)"
    unit="zotero-bench-${wname}-${ram}-$$-${RANDOM}"
    before_emails="$(read_emails_received "$http_port")"
    : > "$TIME_OUT"
    : > "$RESP_OUT"
    : > "$APP_LOG"

    cmd=("$BENCH_BIN")
    if [[ "$HAS_GNU_TIME" -eq 1 ]]; then
      cmd=(/usr/bin/time -v -o "$TIME_OUT" "${cmd[@]}")
    fi
    if [[ "$HAS_SYSTEMD_SCOPE" -eq 1 ]]; then
      cmd=(systemd-run --user --scope --quiet --unit="$unit" -p "MemoryMax=${ram}" -p "MemorySwapMax=0" -p "CPUQuota=${cpu_pct}%" "${cmd[@]}")
    fi

    t_start_ns="$(date +%s%N)"
    env \
      GOMEMLIMIT="$gomemlimit" \
      GOMAXPROCS=1 \
      BENCH_MOCK_BASE_URL="http://127.0.0.1:${http_port}" \
      ZOTERO_ID=12345 \
      ZOTERO_KEY=bench-key \
      LLM_API_KEY=bench-llm \
      SMTP_SERVER=127.0.0.1 \
      SMTP_PORT="$smtp_port" \
      SMTP_SENDER=digest@bench.local \
      SMTP_RECEIVER=you@bench.local \
      SOURCES="$sources" \
      BIORXIV_CATEGORIES="bioinformatics,genomics,synthetic biology,microbiology" \
      ARXIV_CATEGORIES="$arxiv_cat" \
      MAX_PAPER_NUM="$BENCH_MAX_PAPERS" \
      LLM_RPM=0 \
      LLM_TPM=0 \
      LLM_RPD=20 \
      EMBEDDING_RPM=0 \
      EMBEDDING_TPM=0 \
      EMBEDDING_RPD=0 \
      PORT="$app_port" \
      LOG_LEVEL=warn \
      "${cmd[@]}" >"$APP_LOG" 2>&1 &
    APP_PID=$!

    cold_ms="timeout"
    for _ in $(seq 1 250); do
      if ! kill -0 "$APP_PID" 2>/dev/null; then
        cold_ms="exited"
        break
      fi
      if curl -fsS "http://127.0.0.1:${app_port}/healthz" >/dev/null 2>&1; then
        t_ready_ns="$(date +%s%N)"
        cold_ms="$(awk -v a="$t_start_ns" -v b="$t_ready_ns" 'BEGIN{printf "%.1f", (b-a)/1e6}')"
        break
      fi
      sleep 0.02
    done

    # Locate the actual binary PID inside the scope for cgroup discovery and SIGTERM.
    bin_pid="$(pgrep -P "$APP_PID" -f "$(basename "$BENCH_BIN")" 2>/dev/null | head -n1 || true)"
    if [[ -z "$bin_pid" ]]; then
      bin_pid="$(pgrep -f "$BENCH_BIN" 2>/dev/null | head -n1 || echo "$APP_PID")"
    fi
    cgdir=""
    if [[ "$HAS_SYSTEMD_SCOPE" -eq 1 ]]; then
      cgdir="$(find_cgroup_dir "$unit" "$bin_pid" || true)"
    fi

    http_code="000"
    run_ms="0.0"
    if [[ "$cold_ms" != "timeout" && "$cold_ms" != "exited" ]]; then
      t_run_start="$(date +%s%N)"
      http_code="$(curl -sS -o "$RESP_OUT" -w '%{http_code}' -X POST "http://127.0.0.1:${app_port}/" --max-time 300 || echo "000")"
      t_run_end="$(date +%s%N)"
      run_ms="$(awk -v a="$t_run_start" -v b="$t_run_end" 'BEGIN{printf "%.1f", (b-a)/1e6}')"
    fi

    after_emails="$(read_emails_received "$http_port")"
    email_sent="no"
    if [[ "$after_emails" -gt "$before_emails" ]]; then
      email_sent="yes"
    fi

    # Snapshot cgroup stats before stopping the scope.
    peak_mib="$(read_mem_peak_mib "$cgdir")"
    cpu_raw="$(read_cpu_stat "$cgdir")"
    IFS='|' read -r cpu_ms nr_th th_ms <<< "$cpu_raw"

    # Also check OOM events in cgroup v2 memory.events.
    oom_killed=0
    if [[ -n "$cgdir" && -r "${cgdir}/memory.events" ]]; then
      if awk '$1=="oom_kill" && $2>0 {found=1} END{exit !found}' "${cgdir}/memory.events"; then
        oom_killed=1
      fi
    fi

    # Send SIGTERM to the Go server process (not the time wrapper) for clean shutdown.
    if [[ -n "$bin_pid" && "$bin_pid" != "$APP_PID" ]] && kill -0 "$bin_pid" 2>/dev/null; then
      kill -TERM "$bin_pid" >/dev/null 2>&1 || true
    elif kill -0 "$APP_PID" 2>/dev/null; then
      kill -TERM "$APP_PID" >/dev/null 2>&1 || true
    fi

    exit_code=0
    wait "$APP_PID" || exit_code=$?
    APP_PID=""

    rss_mib="n/a"
    if [[ -s "$TIME_OUT" ]]; then
      rss_kb="$(awk -F': ' '/Maximum resident set size/{print $2}' "$TIME_OUT" | tr -d '[:space:]')"
      if [[ -n "$rss_kb" ]]; then
        rss_mib="$(awk -v k="$rss_kb" 'BEGIN{printf "%.2f", k/1024}')"
      fi
      if [[ "$cpu_ms" == "n/a" ]]; then
        u_sec="$(awk -F': ' '/User time \(seconds\)/{print $2}' "$TIME_OUT" | tr -d '[:space:]')"
        s_sec="$(awk -F': ' '/System time \(seconds\)/{print $2}' "$TIME_OUT" | tr -d '[:space:]')"
        if [[ -n "$u_sec" && -n "$s_sec" ]]; then
          cpu_ms="$(awk -v u="$u_sec" -v s="$s_sec" 'BEGIN{printf "%.1f", (u+s)*1000}')"
        fi
      fi
    fi

    status="OK (HTTP ${http_code})"
    if [[ "$oom_killed" -eq 1 || "$exit_code" -eq 137 ]]; then
      status="OOM KILLED"
    elif [[ "$http_code" != "200" ]]; then
      status="FAIL (HTTP ${http_code})"
    fi

    mvcpu="$((cpu_pct * 10)) mvCPU"
    echo "| ${wname} (${zcount}z/${bcount}b/${acount}a) | ${ram} / ${mvcpu} | \`${gomemlimit}\` | ${status} | ${email_sent} | ${cold_ms} | ${run_ms} | ${peak_mib} | ${rss_mib} | ${cpu_ms} | ${nr_th} / ${th_ms} | ${exit_code} |"
  done

  kill "$MOCK_PID" >/dev/null 2>&1 || true
  wait "$MOCK_PID" >/dev/null 2>&1 || true
  MOCK_PID=""
done
