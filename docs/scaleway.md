# Deploying to Scaleway Serverless Containers

This guide covers deploying **Zotero Weekly Research Digest** as a private, scale-to-zero **Scaleway Serverless Container** invoked weekly by a Scaleway CRON trigger.

---

## Why HTTP Server + `min_scale = 0` (Instead of Self-Exit)

Scaleway Serverless Containers run an HTTP request-driven runtime:

- **Do not call `os.Exit(0)` after handling a CRON trigger.** Exiting PID 1 is treated as a container crash and causes restart loops rather than clean shutdown.
- **Hold the CRON HTTP request (`POST /`) open synchronously** until the digest finishes. Scaleway allocates vCPU for active request execution and stops billing once the HTTP response returns.
- **Set `min_scale = 0` and `max_scale = 1`.** After the weekly run returns HTTP `200`, Scaleway bills zero for idle time and scales the container back down to zero after its inactivity window, sending `SIGTERM`.
- The server handles `SIGTERM` / `SIGINT` cleanly with `http.Server.Shutdown` (up to a 30-second drain window) and exits with code `0`.

---

## Recommended Resource Sizing

Sizing is based on empirical Go microbenchmarks (`make bench`) and unprivileged Linux cgroup v2 end-to-end benchmarks (`make bench-e2e`, enforcing `MemoryMax`, `MemorySwapMax=0`, and `CPUQuota` identical to Scaleway/Docker tiers) against 3072-dim embeddings and unthrottled mock APIs.

### Recommended Tier

| Workload | Recommended Scaleway Tier | `GOMEMLIMIT` | `GOMAXPROCS` | Container Timeout | `RUN_TIMEOUT` |
| :--- | :--- | :---: | :---: | :---: | :---: |
| **Typical / Most Users** | **`256 MB / 140 mvCPU`** | `200MiB` | `1` | `3600s` (60m max) | `55m` |
| Ultra-lean (budget / small library) | `128 MB / 70 mvCPU` | `96MiB` | `1` | `3600s` (60m max) | `55m` |
| Very large multi-source libraries | `512 MB / 280 mvCPU` | `420MiB` | `1` | `3600s` (60m max) | `55m` |

> **Why `256 MB / 140 mvCPU` is recommended:** Even under the `stress` workload (`1500` Zotero items, `2000` bioRxiv + `500` arXiv papers, `3072`-dim embeddings), peak RSS is only `48.4 MiB` (~19% of `256 MB`), and `140 mvCPU` doubles CPU throughput over `70 mvCPU` while still using **< 0.3%** of Scaleway's monthly free tier.

### Measured Benchmark Results

- **Production binary size** (`linux/amd64`, stripped static, no debug code): **24.66 MiB** (`25,862,304` bytes)
- **Go microbenchmarks (`make bench`, i7-6700K):**
  - `BenchmarkRerank_TypicalWeekly_300x500_3072d-8`: `10.23 ms/op`, `19.8 MB/op` cumulative (streamed in batches of 32), `837 allocs/op`
  - `BenchmarkRerank_StressWeekly_1500x2500_3072d-8`: `54.85 ms/op`, `99.0 MB/op` cumulative (streamed in batches of 32), `4,138 allocs/op`
  - `BenchmarkRenderAndEncodeEmail_100Papers-8`: `42.75 ms/op`, `10.3 MB/op` cumulative, `14,904 allocs/op`

- **End-to-end cgroup v2 benchmarks (`make bench-e2e`):**

| Workload | Scaleway Tier (RAM / vCPU) | `GOMEMLIMIT` | Status | Email Sent | Cold Start (ms) | Run Wall (ms) | cgroup Peak (MiB) | RSS Peak (MiB) | CPU Used (ms) | Throttled (# / ms) | SIGTERM Exit |
| :--- | :--- | :---: | :--- | :---: | ---: | ---: | ---: | ---: | ---: | ---: | :---: |
| typical (300z/500b/0a) | 128M / 70 mvCPU | `96MiB` | OK (HTTP 200) | yes | 44.2 | 15050.2 | 19.85 | 31.86 | 1057.3 | 151 / 15046.9 | 0 |
| typical (300z/500b/0a) | 256M / 140 mvCPU | `200MiB` | OK (HTTP 200) | yes | 44.1 | 7092.5 | 19.82 | 31.74 | 999.2 | 71 / 6514.5 | 0 |
| typical (300z/500b/0a) | 512M / 280 mvCPU | `420MiB` | OK (HTTP 200) | yes | 45.7 | 3532.9 | 21.91 | 34.03 | 1014.3 | 35 / 2526.9 | 0 |
| stress (1500z/2000b/500a) | 128M / 70 mvCPU | `96MiB` | OK (HTTP 200) | yes | 59.5 | 65065.5 | 35.55 | 46.98 | 4562.7 | 652 / 63432.6 | 0 |
| stress (1500z/2000b/500a) | 256M / 140 mvCPU | `200MiB` | OK (HTTP 200) | yes | 44.2 | 31846.3 | 36.32 | 48.44 | 4471.3 | 319 / 29031.6 | 0 |
| stress (1500z/2000b/500a) | 512M / 280 mvCPU | `420MiB` | OK (HTTP 200) | yes | 42.8 | 14589.6 | 37.68 | 49.04 | 4115.2 | 146 / 10816.4 | 0 |

### Estimated Monthly Free-Tier Usage

With default Gemini free-tier rate limits (`LLM_RPM=5`, `LLM_RPD=20`, `EMBEDDING_TPM=30000`), real wall-clock execution is dominated by API pacing (~5–15 min per weekly run). Assuming a conservative **15 min (900 s) × 4 weekly runs/month = 3,600 s/month**:

| Tier | Memory (GB-s / mo) | % of 400k GB-s Free Tier | vCPU (vCPU-s / mo) | % of 200k vCPU-s Free Tier |
| :--- | ---: | ---: | ---: | ---: |
| `128 MB / 70 mvCPU` | 450 GB-s | 0.11% | 252 vCPU-s | 0.13% |
| **`256 MB / 140 mvCPU`** | **900 GB-s** | **0.23%** | **504 vCPU-s** | **0.25%** |
| `512 MB / 280 mvCPU` | 1,800 GB-s | 0.45% | 1,008 vCPU-s | 0.50% |

---

## Step 1: Build & Push the Production Image

The `Dockerfile` builds a minimal `scratch` image for `linux/amd64` with **zero debug code** (`-tags debug` is never enabled in production builds).

```bash
# Authenticate with Scaleway Container Registry (replace region/namespace as needed)
docker login rg.fr-par.scw.cloud/<your-namespace> -u nologin --password-stdin <<< "$SCW_SECRET_KEY"

# Build & push
docker build --platform linux/amd64 -t rg.fr-par.scw.cloud/<your-namespace>/zotero-arxiv-daily:latest .
docker push rg.fr-par.scw.cloud/<your-namespace>/zotero-arxiv-daily:latest
```

---

## Step 2: Create the Serverless Container

Configure the container in the Scaleway Console (or Terraform / `scw` CLI):

| Setting | Value |
| :--- | :--- |
| **Image** | `rg.fr-par.scw.cloud/<your-namespace>/zotero-arxiv-daily:latest` |
| **Privacy** | **`private`** *(recommended — protects your trigger endpoint with Scaleway IAM)* |
| **Port** | `8080` |
| **Min Scale** | `0` *(scale-to-zero, no idle charges)* |
| **Max Scale** | `1` *(prevents duplicate digest runs)* |
| **Resources** | **`256 MB` RAM / `140 mvCPU`** *(recommended)* |
| **Request Timeout** | `3600s` (60 min max; pair with `RUN_TIMEOUT=55m`) |
| **Healthcheck** | HTTP `GET /healthz` on port `8080` |

### Environment Variables & Secrets

Inject credentials via **Scaleway Secret Manager** (marked as secret in the container settings) and runtime configuration as plain environment variables:

**Secrets:**
- `ZOTERO_ID`
- `ZOTERO_KEY`
- `LLM_API_KEY`
- `EMBEDDING_API_KEY` *(optional; defaults to `LLM_API_KEY`)*
- `SMTP_SERVER`
- `SMTP_PORT` *(default `587`)*
- `SMTP_USERNAME` *(optional; defaults to `SMTP_SENDER` only when `SMTP_PASSWORD` is set)*
- `SMTP_PASSWORD`
- `SMTP_SENDER`
- `SMTP_RECEIVER` *(comma-separated for multiple recipients)*

**Plain environment variables:**
- `SOURCES=biorxiv` *(comma-separated: `arxiv`, `biorxiv`, `medrxiv`)*
- `LOOKBACK_DAYS=7`
- `BIORXIV_CATEGORIES=bioengineering,bioinformatics,genomics,microbiology,molecular biology,synthetic biology` *(default when unset)*
- `ARXIV_CATEGORIES` *(required if `arxiv` is in `SOURCES`)*
- `ARXIV_INCLUDE_CROSS_LIST=false`
- `MEDRXIV_CATEGORIES` *(required if `medrxiv` is in `SOURCES`)*
- `ZOTERO_INCLUDE_PATH` / `ZOTERO_IGNORE_PATH` *(optional comma-separated glob filters)*
- `LLM_MODEL=gemini-3.8-flash`
- `LLM_LANGUAGE=English`
- `LLM_RPM=5`, `LLM_TPM=250000`, `LLM_RPD=20` *(set any to `0` to disable that limiter)*
- `EMBEDDING_MODEL=gemini-embedding-2`
- `EMBEDDING_RPM=100`, `EMBEDDING_TPM=30000`, `EMBEDDING_RPD=1000` *(set any to `0` to disable)*
- `MAX_PAPER_NUM=100`
- `SEND_EMPTY=false`
- `PORT=8080`
- `LOG_LEVEL=info` *(`debug`, `info`, `warn`, `error` — JSON structured logs for Scaleway Cockpit)*
- `RUN_TIMEOUT=55m`
- `GOMEMLIMIT=200MiB`
- `GOMAXPROCS=1`

**Embedded directly in code (not exposed as env vars):**
- Gemini OpenAI-compatible base URL: `https://generativelanguage.googleapis.com/v1beta/openai/`
- Zotero API URL: `https://api.zotero.org`
- arXiv Export API & HTML URLs: `https://export.arxiv.org/api/query`, `https://arxiv.org/html`
- bioRxiv / medRxiv API & RSS URLs: `https://api.biorxiv.org/details`, `https://connect.biorxiv.org/biorxiv_xml.php`, `https://connect.medrxiv.org/medrxiv_xml.php`
- OpenAlex URL: `https://api.openalex.org/works`
- `LLMMaxTokens = 65536`, `EmbeddingBatchSize = 32`

---

## Step 3: Add the Weekly CRON Trigger

In the container's **Triggers** tab, add a **CRON** trigger (all Scaleway CRON expressions are evaluated in **UTC**):

- **Schedule**: e.g. `0 7 * * 1` *(every Monday at 07:00 UTC)*
- **Target**: `POST /` *(the container enforces an atomic in-flight lock and returns `409 Conflict` if a previous run is still active)*
- **Authentication**: automatic via Scaleway IAM when privacy is `private`.

---

## Re-running Benchmarks Later

As your Zotero library or weekly preprint volume grows, re-run the benchmarks with zero API cost:

```bash
# Go microbenchmarks (reranker streaming centroid + HTML/MIME email encoding)
make bench

# Unprivileged Linux cgroup v2 end-to-end benchmark (works without Docker access)
make bench-e2e

# Same benchmark inside the actual scratch Docker image (requires docker group access)
make bench-docker
```

Override workloads or tiers directly via environment variables:

```bash
# format: BENCH_WORKLOADS="name:zotero_items:biorxiv_papers:arxiv_papers"
BENCH_WORKLOADS="xlarge:3000:4000:1500" \
BENCH_TIERS="256M:14:200MiB 512M:28:420MiB" \
make bench-e2e
```
