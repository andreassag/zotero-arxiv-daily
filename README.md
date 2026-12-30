# Zotero-arXiv-Daily (Weekly Research Digest)

[![CI](https://github.com/andreassag/zotero-arxiv-daily/actions/workflows/ci.yml/badge.svg)](https://github.com/andreassag/zotero-arxiv-daily/actions/workflows/ci.yml)
[![Gitleaks](https://github.com/andreassag/zotero-arxiv-daily/actions/workflows/gitleaks.yml/badge.svg)](https://github.com/andreassag/zotero-arxiv-daily/actions/workflows/gitleaks.yml)
[![CodeQL](https://github.com/andreassag/zotero-arxiv-daily/actions/workflows/codeql.yml/badge.svg)](https://github.com/andreassag/zotero-arxiv-daily/actions/workflows/codeql.yml)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go)](https://go.dev/)
[![License: AGPL-3.0](https://img.shields.io/badge/License-AGPL_3.0-blue.svg)](LICENSE)

**Zotero-arXiv-Daily** is a lightweight, statically compiled Go service designed to run weekly on **Scaleway Serverless Containers**. It syncs your personal Zotero reference library, retrieves the past week's preprints from **arXiv**, **bioRxiv**, and **medRxiv**, ranks them using a memory-efficient streaming weighted-centroid embedding scorer, summarizes top papers with an LLM, resolves author affiliations concurrently, and emails a responsive HTML **Weekly Research Digest**.

---

## Features

- **Weekly Multi-Source Preprint Ingestion**: Rolling `LOOKBACK_DAYS` (default `7`) paginated retrieval from:
  - **arXiv** via the Export API (`submittedDate` range + `primary_category` filtering when cross-lists are disabled)
  - **bioRxiv & medRxiv** via paginated `/details/{server}/{start}/{end}/{cursor}` API calls with DOI version deduplication and a full-window RSS fallback
- **Exact Streaming Weighted-Centroid Reranking**: Streams embeddings in fixed batches of 32 and computes recency-weighted cosine similarity in $O((N+M)\cdot D)$ time and $O(\text{batchSize}\cdot D)$ memory (mathematically identical to pairwise scoring).
- **AI-Powered TL;DR Summaries & Rate Limiting**: Generates concise summaries with sliding-window RPM/TPM/RPD rate limiting.
- **Concurrent Affiliation Resolution**: Resolves HTML meta tags and OpenAlex institutions in a bounded worker pool while generating TL;DRs, falling back to the LLM only when web lookup returns empty.
- **Scaleway Serverless Container Ready**: HTTP server (`0.0.0.0:$PORT`, `POST /` CRON handler with overlap protection, `GET /healthz` probe, JSON structured logs for Cockpit, graceful `SIGTERM` shutdown for `min_scale = 0`).
- **Zero Debug Overhead in Production**: Debug/dry-run helpers (`DEBUG` 10-paper cap, `NO_EMAIL`, `SAVE_EMAIL_PATH`, embedding JSON dumps) live behind Go build tag `//go:build debug` and are completely compiled out of the production `scratch` image.
- **Pure Environment-Variable Configuration**: No YAML files or runtime template expansion; credentials and tunable knobs come from env vars, while stable API URLs and constants are embedded directly in code.

---

## Architecture

```mermaid
flowchart LR
    Cron["Scaleway CRON Trigger\n(Weekly UTC)"] -->|POST /| HTTP["HTTP Server (:8080)\n/healthz + SIGTERM"]
    HTTP --> Exec["Executor"]
    Exec --> Zot["Zotero Web API\n(Collections & Items)"]
    Exec --> Ret["7-Day Paginated Retrievers\n(arXiv / bioRxiv / medRxiv)"]
    Zot --> Rank["Streaming Weighted-Centroid\nReranker (batches of 32)"]
    Ret --> Rank
    Rank --> TopK["Top MAX_PAPER_NUM"]
    TopK --> LLM["Rate-Limited LLM TL;DRs"]
    TopK --> Aff["Concurrent Web/OpenAlex\nAffiliations + LLM Fallback"]
    LLM --> Mail["Weekly HTML Digest (SMTP)"]
    Aff --> Mail
    Mail -->|HTTP 200 / 500| Cron
```

---

## Quick Start (Scaleway Serverless Containers)

See **[docs/scaleway.md](docs/scaleway.md)** for the full step-by-step guide (Registry push, IAM privacy, CRON trigger setup, billing/shutdown behavior, and full benchmark tables).

```bash
# 1. Build and push the production linux/amd64 scratch image
docker build --platform linux/amd64 -t rg.fr-par.scw.cloud/<namespace>/zotero-arxiv-daily:latest .
docker push rg.fr-par.scw.cloud/<namespace>/zotero-arxiv-daily:latest

# 2. Deploy as a private Serverless Container:
#    - Resources:       256 MB RAM / 140 mvCPU (recommended; see Sizing below)
#    - Min / Max scale: 0 / 1
#    - Port / Health:   8080, GET /healthz
#    - Timeout:         3600s (pair with RUN_TIMEOUT=55m)
#    - Runtime env:     GOMEMLIMIT=200MiB, GOMAXPROCS=1
#    - CRON trigger:    0 7 * * 1 (UTC) -> POST /
```

### Recommended Sizing (Measured)

Benchmarked with `make bench-e2e` (Linux kernel cgroup v2 `MemoryMax`, `MemorySwapMax=0`, `CPUQuota`, 3072-dim embeddings, unthrottled mock APIs):

| Workload | Scaleway Tier | `GOMEMLIMIT` | Peak RAM (cgroup / RSS) | Unthrottled Run Time | Est. Monthly Free-Tier Usage* |
| :--- | :--- | :---: | :---: | :---: | :---: |
| Typical (`300` Zotero / `500` bioRxiv) | **`256 MB / 140 mvCPU`** *(recommended)* | `200MiB` | 19.8 / 31.7 MiB | 7.1 s | ~0.23% RAM / ~0.25% vCPU |
| Stress (`1500` Zotero / `2000` bioRxiv + `500` arXiv) | `256 MB / 140 mvCPU` | `200MiB` | 36.3 / 48.4 MiB | 31.8 s | ~0.23% RAM / ~0.25% vCPU |
| Minimum budget tier | `128 MB / 70 mvCPU` | `96MiB` | 19.9–35.6 / 31.9–47.0 MiB | 15.1–65.1 s | ~0.11% RAM / ~0.13% vCPU |

*\*Assuming 4 weekly runs/month × 15 min active execution (dominated by Gemini rate limits) vs. Scaleway's 400k GB-s / 200k vCPU-s monthly free tier. Stripped production binary size: **24.66 MiB**.*

---

## Configuration Reference

All configuration is injected via environment variables (copy [.env.example](.env.example) for local runs). Stable URLs (Gemini, Zotero, arXiv, bioRxiv/medRxiv, OpenAlex), `LLMMaxTokens` (`65536`), and `EmbeddingBatchSize` (`32`) are embedded directly in code.

| Variable | Required | Default | Description |
| :--- | :---: | :--- | :--- |
| `ZOTERO_ID` | Yes | — | Numeric Zotero User ID |
| `ZOTERO_KEY` | Yes | — | Zotero API key with read permissions |
| `LLM_API_KEY` | Yes | — | API key for Gemini OpenAI-compatible LLM endpoint |
| `EMBEDDING_API_KEY` | No | `LLM_API_KEY` | Optional separate API key for embeddings |
| `SMTP_SERVER` | Yes* | — | SMTP host (e.g., `smtp.tem.scaleway.com`) |
| `SMTP_PORT` | No | `587` | `587` (STARTTLS), `465` (implicit TLS), or `25` |
| `SMTP_USERNAME` | No | `SMTP_SENDER` *(if password set)* | SMTP auth username |
| `SMTP_PASSWORD` | No | *(empty)* | SMTP password/token |
| `SMTP_SENDER` | Yes* | — | Sender address |
| `SMTP_RECEIVER` | Yes* | — | Comma-separated recipient address(es) |
| `SOURCES` | No | `biorxiv` | Comma-separated: `arxiv`, `biorxiv`, `medrxiv` |
| `LOOKBACK_DAYS` | No | `7` | Rolling fetch window in days |
| `BIORXIV_CATEGORIES` | If enabled | 6 bio defaults | Comma-separated bioRxiv subjects |
| `ARXIV_CATEGORIES` | If enabled | — | Comma-separated arXiv categories (e.g., `cs.AI,cs.LG`) |
| `ARXIV_INCLUDE_CROSS_LIST` | No | `false` | Include cross-listed arXiv papers |
| `MEDRXIV_CATEGORIES` | If enabled | — | Comma-separated medRxiv subjects |
| `ZOTERO_INCLUDE_PATH` | No | — | Comma-separated collection glob includes |
| `ZOTERO_IGNORE_PATH` | No | — | Comma-separated collection glob excludes |
| `LLM_MODEL` | No | `gemini-3.8-flash` | LLM model name for TL;DRs |
| `LLM_LANGUAGE` | No | `English` | Summary output language |
| `LLM_RPM` / `LLM_TPM` / `LLM_RPD` | No | `5` / `250000` / `20` | LLM rate limits (`0` disables a limit) |
| `EMBEDDING_MODEL` | No | `gemini-embedding-2` | Embedding model name |
| `EMBEDDING_RPM` / `EMBEDDING_TPM` / `EMBEDDING_RPD` | No | `100` / `30000` / `1000` | Embedding rate limits (`0` disables a limit) |
| `MAX_PAPER_NUM` | No | `100` | Max ranked papers included in the digest |
| `SEND_EMPTY` | No | `false` | Send an email even when no papers match |
| `PORT` | No | `8080` | HTTP server listen port |
| `LOG_LEVEL` | No | `info` | `debug`, `info`, `warn`, `error` |
| `RUN_TIMEOUT` | No | `55m` | Max single digest execution duration |

*\*Required unless running a `-tags debug` binary with `NO_EMAIL=true`.*

---

## Local Development & Benchmarking

### Prerequisites

- [Go](https://go.dev/) 1.26+
- `make`
- *(Optional)* Docker (for `make docker-build` / `make bench-docker`)

### Getting Started

```bash
cp .env.example .env
# Edit .env with your credentials

make setup-hooks
make test
make run-no-email   # Builds with -tags debug -once, skips SMTP, saves email_output.html
```

### Makefile Reference

| Target | Description |
| :--- | :--- |
| `make build` | Build production static binary (`bin/zotero-arxiv-daily`, zero debug code) |
| `make build-debug` | Build debug/dry-run binary (`-tags debug`) |
| `make run` | Run once locally (`-once`) loading `.env` |
| `make run-server` | Run the Scaleway-compatible HTTP server locally on `:8080` |
| `make run-no-email` | Dry-run (`-tags debug -once`, `NO_EMAIL=true`, saves `email_output.html`) |
| `make docker-build` | Build the production `scratch` Docker image (`linux/amd64`) |
| `make test` | Run unit tests with `-race` for both production and `-tags debug` builds |
| `make test-coverage` | Generate HTML coverage report at `coverage/coverage.html` |
| `make bench` | Run Go microbenchmarks for reranker and email encoding |
| `make bench-e2e` | Run unprivileged Linux cgroup v2 benchmark across Scaleway tiers |
| `make bench-docker` | Run cgroup benchmark inside the `scratch` Docker image |
| `make fmt` / `make vet` / `make lint` | Format, vet (default, `debug`, `bench`), and run `golangci-lint` |
| `make vulncheck` / `make gitleaks` | Vulnerability and secret scanning |
| `make release-snapshot` | Validate GoReleaser packaging without publishing |
| `make clean` | Clean build binaries, coverage reports, and temp artifacts |

---

## License

Distributed under the [AGPL-3.0 License](LICENSE).
