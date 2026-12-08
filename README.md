# proxy2api

> **English** | [中文文档](README.zh-CN.md)

**An OpenAI-compatible image generation gateway backed by a ChatGPT account pool.** Turn a pool of upstream ChatGPT web sessions into a stable, billable, production-grade Images API — with automated account provisioning, quota-aware scheduling, and a full operations console.

Backend: Go + [fun](https://github.com/chiyilab/fun) single-endpoint RPC + sqlc/SQLite. Frontend: Vue 3 + TypeScript + Naive UI. Single-container deployment, source repo is the entire build input.

![License](https://img.shields.io/badge/license-MIT-blue)

## What it does

```
your users ──── vivid protocol ────▶ proxy2api ──web protocol──▶ ChatGPT account pool
                                      │
                                      ├─ account pool: health, quotas, cooldowns
                                      ├─ outlook pool: verification mail fetching
                                      └─ registrar: automated account provisioning
```

Downstream callers see a familiar OpenAI surface:

| Method | Path | Description |
|---|---|---|
| `POST` | `/v1/generate` | Generation job — NDJSON stream: first frame carries `jobId`, blank-line heartbeats, terminal frame returns a signed download URL; resend `{"jobId"}` to resume after disconnects |
| `POST` | `/v1/uploads` | Create a presigned upload session for reference assets |
| `PUT` | `/v1/upload/{key}` | HMAC-signed upload target (no Bearer required) |
| `GET` | `/v1/file/{key}` | HMAC-signed download for results and references |
| `GET` | `/v1/models` | Enabled models with capability specs (vivid shape) |
| `GET` | `/v1/balance` | 404 by design — upstream account pools have no balance concept |

The surface is the **vivid protocol** — the same contract [vivid2api](https://github.com/chiyilab) and image2api upstream channels speak, so proxy2api can cascade directly into an image2api gateway as a channel. Legacy OpenAI-style endpoints (`/v1/images/generations`, `/v1/images/edits`) remain available for existing clients.
| `GET` | `/v1/models` | Available model list |

Upstream, everything hard is already solved inside the gateway:

- **Session engineering**: sentinel handshake, PoW/Turnstile solving, SSE streaming with idle watchdogs, conversation polling with content-policy fail-fast
- **Reference image pipeline**: direct-upload of reference assets, input/output ID isolation (input refs are never returned as products)
- **Quota-aware scheduling**: per-account quota probing, cooldown on limits, automatic account rotation on failure — retries never burn your whole pool
- **Self-healing supply**: Outlook mailbox pool fetches verification mails; the registrar can provision new pool accounts end-to-end

## Operations console

| Page | What you get |
|---|---|
| Dashboard | KPIs, pool health, quota overview |
| Pool | Account inventory, status, running counts, cooldowns |
| Outlooks | Mailbox pool for verification mail |
| Models | Model mapping and availability |
| Logs | Per-request traceability — prompt, account, duration, failure reason |
| Stats | Daily reports, 90-day series |
| Settings | Billing, registration, system configuration |

## Billing built in

Per-image pricing with user balances, API keys issued from the console, automatic accounting per generation, and daily statistics. Failed generations don't silently charge — billing is tied to terminal job state.

## Deployment (Docker / Dokploy)

The repo root `docker-compose.yml` embeds the full multi-stage build (`dockerfile_inline`) — no separate Dockerfile needed. On Dokploy, create a **Compose** service and paste the file as-is.

**Required environment variables:**

| Variable | Description |
|---|---|
| `JWT_SECRET` | Login session signing key. **If unset, all sessions invalidate on restart** |
| `DATA_SECRET` | AES-256-GCM key for credentials/API keys at rest. **Changing it orphans all existing ciphertext — fix it once and back it up** |

**Optional:**

| Variable | Default | Description |
|---|---|---|
| `APP_DOMAIN` | `proxy1.cyi.cc` | Traefik routing domain |
| `LOG_RETENTION_DAYS` | `1` | Request log retention days (`≤0` keeps forever) |
| `GOMEMLIMIT` | `24GiB` | Go heap soft limit |
| `MEM_LIMIT` | `28g` | Container hard memory cap |

**Storage**: single volume at `/data` — SQLite (accounts, settings, logs) lives there; recreating the container never loses data.

**Health checks**: `/livez` `/healthz` `/readyz` built in, wired in the compose healthcheck.

## Security notes

- All upstream credentials are AES-256-GCM encrypted at rest; encryption keys never enter the database
- `DATA_SECRET` is the single most important secret in the system — losing it means re-importing every account
- This project automates interactions with third-party web services. You are responsible for complying with their terms and applicable laws; use your own accounts and infrastructure.

## License

MIT
