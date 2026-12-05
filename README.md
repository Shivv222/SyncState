# StateSync Web: fuel dispatch planning that resumes itself

A web app that remembers **exactly what you were doing**, not just what you saved, and lets you continue from that moment on another device, even after losing the network. The domain is fuel dispatch: a 5-step trip plan (**Tanker → Driver → Route → Review → Dispatch**) that ends in a real side effect.

Design doc: [StateSync-Web.md](StateSync-Web.md) (problem statement SNH-WD-01).

## Results

Measured on a laptop (Windows 11, localhost, Go 1.25, Postgres 17).

| Metric | Value |
|---|---|
| Randomized convergence scenarios | **10,000 runs, 0 divergences** (1.39 M ops: 758,901 applied, 546,686 rejected, 88,083 conflicts) |
| p95 sync latency, device A → device B | **0.65 ms** (Postgres) · 0.55 ms (in-memory) |
| Restore on a new device (state after 5,501 events) | **2.2 ms p95** over the wire · **87 ms median** from page start to a usable restored view in a fresh browser (including WASM startup) |
| Max offline ops replayed successfully | **5,000 / 5,000** in 166 ms (one reconnect) |
| Server restart | state rebuilt from snapshot + event log, **byte-identical** |
| End-to-end demo (2 Chromium devices) | passes against the in-memory store, Postgres, and the Vite dev server |

Each scenario in the convergence test runs 5 devices for 400 steps with 10% dropped messages, 10% duplicated, 30% reordered, devices going offline, roles changing mid-flight, and clocks skewed ±2 s. After the network heals it asserts that every device's state is byte-identical to the server, that no business invariant was violated at any step (server or any device's optimistic view), that rebuilding from the log reproduces the state, and that no idempotency key ran twice.

## Run it

Needs Go 1.25+ and Node 20+.

```bash
# 1. Build the shared engine to WebAssembly (into web/public)
cd web && npm install && npm run wasm

# 2. Dev: Go server on :8080 (in-memory store), Vite on :5173 (proxies /api and /ws)
cd server && go run ./cmd/server
cd web && npm run dev
```

**Production-like single binary** (Go serves the built app, service worker included):

```bash
cd web && npm run build
cd server && STATIC_DIR=../web/dist DATABASE_URL=postgres://… go run ./cmd/server
```

**Docker** (Postgres + app on :8080): `docker compose up --build`

Server environment variables: `DATABASE_URL` (omit to use the in-memory store), `ADDR` (default `:8080`), `STATIC_DIR`, `ACTION_LATENCY_MS` (simulated depot/SMS call, default 1500), `NOTIFY_FAIL_RATE` (0–1), `ALLOWED_ORIGINS`.

## Demo (2 minutes)

Open `http://localhost:8080`. A first-time visitor gets a private session and a **Load a sample trip** button. Every user is a dispatcher (roles are fixed by the server).

For the second device, press **📱 Use another device**: scan the QR code with a phone on the same Wi-Fi, or choose **Open side by side** to get two devices in one window (each half has its own IndexedDB and its own network switch). **⚡ Simulate problems** turns off this device's internet or loses the next request.

You can also pin devices by URL: `?device=laptop-a&label=Laptop%20A&user=u_demo` and `?device=tablet-b&label=Tablet%20B&user=u_demo`. You can also click through every step below with `npm run e2e` (Playwright; add a folder argument to save screenshots).

1. Laptop: create a trip, pick tanker and driver, reach **Set route**, add stops, start typing "Ibri".
2. Laptop: **Simulate problems → Turn off internet**. Keep editing (e.g. fuel quantity): the badge shows `Offline · 1 change waiting`.
3. Tablet: the handoff card shows *Continue from Laptop A, TRP-xxxx · step 3/5 · was typing stop "Ibri"*. Click **Resume here**: same step, same half-typed stop.
4. Tablet: change the fuel quantity.
5. Laptop: reconnect. Fuel quantity is a critical field, so a **conflict card** appears on both devices. Pick a version.
6. Tablet: continue to Dispatch. Turn on **Lose my next request**, then press Dispatch. Both devices show **Sent · no reply yet**. On the laptop, **Check status** says the depot never received it, and **Retry** dispatches it, once.
7. **History**: drag the slider back and watch the WASM engine rebuild the session event by event.
8. After dispatch, **Live delivery tracking** shows the tanker driving the real road route (OSRM over OpenStreetMap) from the depot through each delivery, at the same position on every screen.

Roles: the server gives every user the dispatcher role (`store.FixedRole`). The engine still enforces roles and replays them permission-aware, and the simulator still changes roles mid-flight, but the demo has no role switching.

## How it works

```
server/
  internal/engine   Shared merge engine. Pure Go: no I/O, no clocks, no randomness.
                    Compiled into the server and, via GOOS=js GOARCH=wasm, into the browser.
  internal/hlc      Hybrid logical clock (string-sortable "wall:logical:node")
  internal/syncer   Room per user: total order, dedupe, validate, persist, fan out
  internal/ledger   Idempotent actions (dispatch, notify driver)
  internal/store    Store interface + in-memory + Postgres (pgx) implementations
  internal/sim      Deterministic multi-device chaos simulator
  internal/api      WebSocket + REST
  cmd/server        Server binary · cmd/wasm: engine for the browser · cmd/bench: latency numbers
web/
  src/lib/sync.ts   Capture → IndexedDB outbox → WebSocket; server events → confirmed state
  src/lib/engine.ts Loads engine.wasm
  src/machines/     XState workflow machine (guards call the WASM engine)
  src/components/   Trip wizard, conflict cards, ledger, handoff card, timeline, demo panel
  e2e/demo.mjs      The demo script, automated in Chromium
```

**The core idea.** Each user's ops get one total order on the server (`seq`). The engine is deterministic, so any device that applies the same log gets the same state. Convergence comes from the design, and the simulator checks it. A device shows `view = engine(confirmed state + its own pending ops)`, using the same WASM engine as the server, so its optimistic view follows the server's rules too.

**Merge rules per tier** (in [apply.go](server/internal/engine/apply.go)):

| Tier | Example | Rule |
|---|---|---|
| Ephemeral | screen, scroll, half-typed stop | latest HLC wins, never a conflict |
| Workflow | step 3 of 5 | `step.set{from,to}`: rejected as stale if `from` ≠ the current step; no skipping |
| Document | stops, tanker, notes | add/remove set + per-field last-writer-wins by HLC |
| Critical | fuel quantity, driver | each edit carries `base` (the version it saw); if someone else wrote since, a conflict holds every candidate until a user chooses |
| Invariants | "past the route step ⇒ a depot, ≥ 1 delivery stop and fuel > 0" | every op is applied to a copy and committed only if the trip is still valid |

**Replay rule.** The log stores the decision made at the time. Replay skips rejected ops and re-applies accepted ones without re-checking permissions, so revoking a role later can't rewrite history. The server, the devices and the timeline all replay this way.

**Action ledger.** `intended → sent → confirmed | failed` is synced state, and its status only moves forward. The server's `action_ledger` table has the idempotency key as its primary key, so racing retries from any number of devices run the action once (see [ledger_test.go](server/internal/ledger/ledger_test.go), 8 concurrent retries → 1 execution). Two devices dispatching the same trip with different keys: the second is confirmed as "already dispatched by …".

## Bugs the simulator found

These two only showed up under randomized chaos, which is why the harness exists:

1. **Phantom conflicts on resolve.** Conflict ids were derived from the op that raised them, so a device's optimistic view invented a different id than the server, and its "keep this value" targeted a conflict that never existed. Fix: resolution targets the field (there is at most one open conflict per field).
2. **Conflicting with yourself.** When one device's two edits to a critical field arrived out of order, the engine flagged a conflict between the device and itself. Fix: a conflict needs an unseen write by *someone else*. A device racing its own edits gets newest-HLC-wins.

## Tests

```bash
cd server
go test ./...                                   # engine, ledger, 300 sim runs, determinism
SIM_RUNS=10000 go test ./internal/sim -v        # the full soak
go test -race ./internal/engine ./internal/ledger ./internal/api ./internal/auth ./internal/metrics
go run ./cmd/bench                              # latency / restore / offline replay (server must be running)
cd web && npm run e2e                           # demo script in Chromium (server must be running)
```

CI ([.github/workflows/ci.yml](.github/workflows/ci.yml)) runs all of the above except the 10k soak, which it runs at 1,000.

## Where this differs from the design doc

| Doc | Built | Why |
|---|---|---|
| TinyGo → WASM | standard Go `GOOS=js GOARCH=wasm` (3.2 MB, ~0.9 MB gzipped, precached by the service worker) | TinyGo wasn't installed. The engine has no dependencies, so switching is a build-flag change |
| sqlc | pgx with hand-written SQL | about 10 queries. Not worth a codegen step |
| TanStack Router, shadcn/ui | URL query state + small Tailwind components | fewer moving parts for the same restorable-URL behavior |
| Cognito | `AUTH_MODE=cognito`: hosted sign-in (code + PKCE), ID token verified on the server ([auth.go](server/internal/auth/auth.go)); `AUTH_MODE=demo` keeps the no-sign-in `?user=` sessions | demo mode stays the default for local runs |
| LISTEN/NOTIFY fan-out | one Fargate task; rooms are per user; deploys stop the old task before starting the new one | a user's room must live in one process. Scaling out needs LISTEN/NOTIFY (or Redis) fan-out, or routing by user |
| `events.seq BIGSERIAL` | per-user `seq` assigned by the room, `UNIQUE(user_id, id)` for dedupe | per-user total order is the thing devices catch up on |

**Not built:** multi-task fan-out (see the row above).

## Deploy to AWS

**Quickest (showcase):** one EC2 server, public HTTPS link, no sign-in. See **[deploy/ec2/README.md](deploy/ec2/README.md)**.
Full record of the live deployment, with every step explained: **[docs/AWS-DEPLOYMENT.md](docs/AWS-DEPLOYMENT.md)**.

Live showcase: **https://15-207-55-186.sslip.io**

Full production design: **[DEPLOY.md](DEPLOY.md)**.

| | Production design ([infra/terraform](infra/terraform)) | Budget ([deploy/ec2](deploy/ec2)) |
|---|---|---|
| Front door | CloudFront (HTTPS) → S3 app + ALB for `/api`, `/ws` | Caddy (Let's Encrypt HTTPS) |
| Server | ECS Fargate, image in ECR | Docker on one EC2 instance |
| Database | RDS PostgreSQL (private subnets, TLS) | Postgres container |
| Sign-in | Cognito hosted UI | demo, or Cognito |
| Monitoring | CloudWatch dashboard + alarms: sync latency, restore time, conflict rate | container logs |
| Deploys | GitHub Actions (OIDC role, no stored keys) or `scripts/deploy.sh` | paste `user-data.sh` at launch; `git pull && start.sh` to update |
| Cost | ~US$45–60/month | ~US$8–10/month |

Metrics reach CloudWatch without the AWS SDK: once a minute the server prints a
CloudWatch [Embedded Metric Format](https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/CloudWatch_Embedded_Metric_Format.html)
line (p50/p95 sync latency and restore time as measured by the browsers, server
apply/restore time, ops, conflict rate, connections), and CloudWatch Logs turns it into metrics.

### Server configuration

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `:8080` | listen address |
| `DATABASE_URL` or `PGHOST`/`PGUSER`/`PGPASSWORD`/`PGDATABASE`/`PGSSLMODE` | none: in-memory | Postgres connection |
| `STATIC_DIR` | none | serve the built app from this folder |
| `AUTH_MODE` | `demo` | `demo` (no sign-in) or `cognito` |
| `COGNITO_REGION`, `COGNITO_USER_POOL_ID`, `COGNITO_CLIENT_ID`, `COGNITO_DOMAIN` | none | required when `AUTH_MODE=cognito` |
| `ALLOWED_ORIGINS` | `localhost:*,127.0.0.1:*` | extra WebSocket origins (comma-separated hosts) |
| `ACTION_LATENCY_MS` | `1500` | simulated depot response time |
| `METRICS_EMF` | `off` | `on` = print CloudWatch metric lines every minute |
| `LAN_DISCOVERY` | `on` | `/api/lan` for the QR code on local runs; off in the cloud |
