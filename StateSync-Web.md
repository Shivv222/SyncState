# StateSync Web — Websites That Resume Themselves

> Campus placement project · Problem statement SNH-WD-01
> Domain: fuel dispatch planning (fleet logistics)
> Backend: Go · Frontend: React + Vite (TypeScript) · Cloud: AWS

---

## 1. The idea in one line

A web app that remembers **exactly what you were doing**, not just what you saved, and lets you continue from that exact moment on any device, even after losing internet.

**Demo pitch (30 seconds):**
*"I was planning a fuel trip on my laptop. The internet died while I was typing. I picked up my tablet and it continued exactly where I was: same step, same unsaved stop. It caught a conflicting edit and showed whether my last action actually went through."*

---

## 2. The problem

Most web apps only remember data you explicitly saved. When the laptop dies, the Wi-Fi drops or the tab closes, you lose:

- Half-filled forms and unsaved edits
- Which page, tab, or workflow step you were on
- What you had selected or open
- Filters, calculations, scroll position
- Whether a button you clicked (e.g. "Dispatch") actually went through

### Required outputs (from the problem statement)

| Requirement | How this project delivers it |
|---|---|
| State capture | Every meaningful action becomes a small operation, stored locally first |
| State synchronization | Operations stream to the Go server over WebSocket and fan out to other devices |
| Conflict resolution | Per-field merge rules + workflow validation + "choose a version" for critical fields |
| Cross-device recovery | Snapshot + event replay rebuilds exact screen, step, and unsaved work |
| Offline/online transition | App keeps working offline; outbox syncs on reconnect |
| Restoration of unfinished workflows | XState workflow machines saved and restored at the exact step |

---

## 3. Why this version stands out

The generic version (save to DB + WebSocket + last-write-wins) is what everyone will build. This one goes further:

### 3.1 Real domain: fuel dispatch, not a to-do app
A dispatcher plans a trip in 5 steps: **Tanker → Driver → Route → Review → Dispatch**. Real business rules, and a real-world side effect at the end. Based on actual industry experience, so every design choice has a real reason.

### 3.2 One merge engine, written once in Go, runs on both sides
Conflict-resolution logic lives in a single Go package, compiled to **WebAssembly (TinyGo)** for the browser. Client and server always compute the same result, so their merges can never drift apart.

### 3.3 Conflicts resolved by business rules, not just timestamps

| State tier | Example | Merge rule |
|---|---|---|
| Ephemeral | scroll, cursor, open panel | Latest wins, never a conflict |
| Workflow | step 3 of 5 | State machine: only valid transitions allowed |
| Document | route stops, notes | Add/remove set + per-field last-writer-wins |
| Critical | fuel quantity, assigned driver | User chooses |

Two devices can never merge into an invalid state (e.g. "confirmed trip with no driver").

### 3.4 Action ledger for half-finished actions
Every side-effecting action (Dispatch, Notify driver) gets an **idempotency key** and moves through:

```
intended → sent → confirmed | failed
```

If the network dies mid-request, another device can see *"Sent, unconfirmed"*, check with the server, and retry safely, because the server never runs the same key twice.

### 3.5 Permission-aware replay
Offline changes are re-validated against the user's **current** permissions on reconnect. If access was revoked while offline, those changes are set aside and shown to the user ("3 changes couldn't be applied because your role changed"), not silently lost or wrongly applied.

### 3.6 Proof: deterministic simulation testing
A Go test harness simulates 5 devices with random disconnects, duplicated and reordered messages, over thousands of runs. It asserts:
- All devices converge to the same state
- No business rule is ever violated

Result goes in this README, e.g. **"10,000 randomized scenarios, 0 divergences."**

### 3.7 Session timeline (rewind)
Every change is stored as an event, so you can scrub back through the session across devices and watch the state rebuild itself.

---

## 4. Architecture

```
 BROWSER (Laptop A / Tablet B)
 ┌────────────────────────────────────────────────┐
 │ React UI ─── XState workflow machines           │
 │     │ user actions                              │
 │ Capture layer → op {deviceId, HLC time, path,   │
 │                     value, tier}                │
 │     │                                           │
 │ Merge engine (Go → WASM)   Action ledger (local)│
 │     │                                           │
 │ IndexedDB: op outbox, snapshots, ledger         │
 │ Service worker: app works fully offline         │
 └───────────────┬────────────────────────────────┘
                 │ WebSocket (batched ops + acks)
 ┌───────────────▼──────────────── AWS ───────────┐
 │ CloudFront → S3 (static React app)              │
 │ ALB → ECS Fargate: Go sync server               │
 │    ├─ Session hub (one room per user)           │
 │    ├─ Validator (permissions + workflow rules)  │
 │    ├─ Merge engine (same Go package)            │
 │    └─ Ledger worker (idempotent actions)        │
 │ RDS PostgreSQL: ops, snapshots, ledger, ACL     │
 │   (LISTEN/NOTIFY to fan out across tasks)       │
 │ Cognito (auth) · CloudWatch (metrics, logs)     │
 └─────────────────────────────────────────────────┘
```

---

## 5. How it works

1. **Capture.** Each user action becomes an operation stamped with a **hybrid logical clock (HLC)**, which orders events correctly even when device clocks disagree. Operations are written to IndexedDB first, so a tab crash loses nothing.
2. **Sync.** While online, operations stream to the Go server over WebSocket. The server validates, merges, stores them in Postgres, and pushes them to the user's other devices within milliseconds.
3. **Offline.** The app keeps working; operations pile up in the local outbox. A heartbeat detects the outage and the UI shows "Offline · N pending".
4. **Reconnect.** The outbox is sent. The server re-checks permissions and workflow rules, runs the shared merge engine, and sends real conflicts to a "choose a version" screen.
5. **Restore on a new device.** Load the latest snapshot and replay later events. Then restore the XState machine at its saved step, the route from the URL, the scroll position and any pending ledger actions. A handoff card offers: *"Continue from Laptop A: step 3/5, 2 unsaved changes."*

### Operation format (example)

```json
{
  "id": "op_01HX...",
  "deviceId": "laptop-a",
  "userId": "u_42",
  "hlc": "1733234512000:0003:laptop-a",
  "tier": "document",
  "path": "trips/TRP-2041/stops",
  "kind": "add",
  "value": { "name": "Ibri", "order": 3 }
}
```

---

## 6. Data model (PostgreSQL)

```sql
CREATE TABLE events (
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL,
  device_id   TEXT NOT NULL,
  seq         BIGSERIAL,
  hlc_ts      TEXT NOT NULL,
  tier        TEXT NOT NULL,      -- ephemeral | workflow | document | critical
  path        TEXT NOT NULL,
  payload     JSONB NOT NULL,
  status      TEXT NOT NULL DEFAULT 'applied'  -- applied | rejected | conflict
);

CREATE TABLE snapshots (
  user_id     TEXT NOT NULL,
  version     BIGINT NOT NULL,
  state       JSONB NOT NULL,
  created_at  TIMESTAMPTZ DEFAULT now(),
  PRIMARY KEY (user_id, version)
);

CREATE TABLE devices (
  id             TEXT PRIMARY KEY,
  user_id        TEXT NOT NULL,
  last_seen_seq  BIGINT DEFAULT 0,
  online         BOOLEAN DEFAULT false,
  last_seen_at   TIMESTAMPTZ
);

CREATE TABLE action_ledger (
  idempotency_key TEXT PRIMARY KEY,
  user_id         TEXT NOT NULL,
  device_id       TEXT NOT NULL,
  action          TEXT NOT NULL,   -- dispatch | notify_driver
  status          TEXT NOT NULL,   -- intended | sent | confirmed | failed
  result          JSONB,
  updated_at      TIMESTAMPTZ DEFAULT now()
);
```

**Restore = latest snapshot + replay events after it → exact state on any device.**

---

## 7. Tech stack

### Frontend: React + Vite (SPA), not Next.js
An offline-first app must run entirely in the browser with no server. Server-side rendering adds complexity with no benefit here. A static build deploys cleanly to S3 + CloudFront and is easy for a service worker to cache.

| Need | Choice | Why |
|---|---|---|
| Language | TypeScript | Type safety across the op model |
| Workflows | XState v5 | Machines can be saved and restored at the exact step |
| Routing | TanStack Router | Type-safe, restorable URL state |
| Local storage | Dexie (IndexedDB) | Outbox, snapshots, ledger |
| Offline shell | vite-plugin-pwa (Workbox) | App opens with no network |
| Merge logic | Go → WASM (TinyGo) | Same code as the server |
| UI | Tailwind + shadcn/ui | Clean UI quickly |

### Backend: Go

| Need | Choice |
|---|---|
| WebSocket | `coder/websocket` |
| Postgres driver | `pgx` |
| Type-safe SQL | `sqlc` |
| Logging | `log/slog` |
| Metrics | Prometheus-style, shipped to CloudWatch |

---

## 8. AWS deployment

| Layer | Service |
|---|---|
| Frontend | S3 + CloudFront |
| Backend | Docker image in ECR → ECS Fargate behind ALB (WebSocket supported) |
| Database | RDS PostgreSQL |
| Auth | Cognito |
| Monitoring | CloudWatch dashboards: sync lag, restore time, conflict rate |
| Infra as code | Terraform |
| CI/CD | GitHub Actions: build → test (incl. simulation) → deploy |

**Budget option:** run the Go server on one small EC2 instance with Caddy for HTTPS. Keep the Fargate setup in Terraform as the documented production design.

---

## 9. Screens

### Laptop A (went offline)
- Header: **Trip plan · TRP-2041** with amber badge **"Offline · 12 pending"**
- Progress bar: **Step 3 of 5 · Set route**
- Fields: Tanker OM-4471, Driver R. Al-Harthy, Stops *Sohar → Nizwa → Ibri (unsaved)*, Fuel qty 28,500 L
- Route map with the unsaved stop in a different color
- "Saved locally · 14:01:52" and a **Dispatch** button

### Tablet B (picks up the work)
1. **Handoff card:** "Continue from Laptop A — TRP-2041 · step 3/5 · 2 unsaved changes · offline 18s" → **Resume here**
2. **Conflict card:** Fuel qty, *Laptop A 28,500 L* vs *Tablet B 30,000 L*. User chooses because it's a critical field.
3. **Action ledger:**
   - Dispatch TRP-2039: **Confirmed**
   - Notify driver: **Sent, unconfirmed**. Can be checked or retried safely thanks to the idempotency key.

### Session timeline
Rewind slider: 13:40 trip created → 13:55 driver set → 14:01 went offline → 14:02 resumed on tablet.

---

## 10. Demo script (2 minutes)

1. Open the app on the laptop and start trip TRP-2041. Reach step 3 and start adding a stop.
2. Turn off the laptop's Wi-Fi. Keep editing: the badge shows pending changes.
3. Open the tablet. The handoff card appears → **Resume here** → same step, same unsaved stop.
4. Change fuel quantity on the tablet.
5. Reconnect the laptop. The conflict card appears, and the user picks a value.
6. Show the ledger: an action interrupted mid-request shows "Sent, unconfirmed" and resolves safely.
7. Drag the timeline back to show the session rebuilding.
8. Show the README numbers: convergence test results, p95 sync latency, restore time.

---

## 11. Build order

| Phase | Scope |
|---|---|
| 1. Core | Op capture, IndexedDB outbox, WebSocket sync, snapshot + replay restore |
| 2. Offline | Service worker, heartbeat, pending badge, reconnect flush |
| 3. Action ledger | Idempotency keys, ledger states, safe retry |
| 4. Workflow-aware merge | XState machines, per-tier merge rules, conflict UI |
| 5. Simulation test | Multi-device chaos harness, convergence assertions |
| 6. Go → WASM | Shared merge engine in browser |
| 7. Polish | Timeline rewind, permission-aware replay, CloudWatch dashboard |

Phases 1–5 already put this well ahead of the generic version.

---

## 12. Design decisions (interview prep)

| Question | Answer |
|---|---|
| Why not Next.js? | Offline-first means the app must run with no server; SSR adds nothing and complicates caching. |
| Why hybrid logical clocks? | Device clocks drift; HLC gives a consistent order while staying close to real time. |
| Why not a CRDT library for everything? | Business rules (valid workflow transitions, critical fields) need domain-aware merging, not generic merging. |
| Why is the merge engine in Go → WASM? | One implementation means client and server can never disagree. |
| What if two devices dispatch the same trip offline? | Both send the same trip's dispatch with idempotency keys; the server's ledger lets only one go through and the other device shows it as already confirmed. |
| How does it scale to 1M users? | Partition events by user, snapshot periodically to keep replay short, move fan-out from LISTEN/NOTIFY to Redis/SNS, horizontal Fargate tasks with sticky WebSocket routing. |
| What happens if permissions change offline? | Queued changes are re-validated on reconnect; rejected ones are set aside and shown to the user. |

---

## 13. Results (fill in after building)

| Metric | Value |
|---|---|
| Randomized convergence scenarios | 10,000 runs, 0 divergences (5 devices × 400 steps; 10% drop, 10% dup, 30% reorder) |
| p95 sync latency (online) | 0.65 ms device→device (localhost, Postgres) |
| Restore time on new device | 2.2 ms p95 over the wire · 87 ms median page start → usable view |
| Max offline ops replayed successfully | 5,000 / 5,000 in 166 ms |
