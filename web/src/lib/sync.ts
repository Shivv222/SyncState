// The device side of sync: capture → IndexedDB outbox → WebSocket → server,
// and server events → confirmed state. What the UI shows is always
//
//     view = engine.applyOps(confirmed, outbox)
//
// computed by the same Go engine the server runs.

import { getAuth } from './auth'
import { DeviceDB, type SetAsideRow } from './db'
import { Engine } from './engine'
import { HLC } from './hlc'
import { newId, type Identity } from './identity'
import {
  emptyState,
  type DeviceInfo,
  type DeviceUI,
  type LedgerEntry,
  type Op,
  type OpResult,
  type Role,
  type ServerEvent,
  type State,
} from './types'

export type Connection = 'connecting' | 'online' | 'offline'

export interface Snapshot {
  ready: boolean
  error?: string
  identity: Identity
  connection: Connection
  forcedOffline: boolean
  dropNextAction: boolean
  role: Role
  seq: number
  confirmed: State
  view: State
  pending: Op[]
  setAside: SetAsideRow[]
  devices: DeviceInfo[]
  offlineSince: number | null
  lastSyncedAt: number | null
  lastSavedAt: number | null
  rtt: number | null
  syncLatency: number | null // last own op: emitted → back from server, ms
  restoreMs: number | null // time from page start to a usable restored view
  toast?: { text: string; tone: 'info' | 'warn' | 'error'; at: number }
}

interface ServerMsg {
  type: 'welcome' | 'events' | 'ack' | 'pong' | 'presence' | 'role' | 'error'
  welcome?: {
    seq: number
    snapshot?: { seq: number; state: State }
    events: ServerEvent[]
    devices: DeviceInfo[]
    role: Role
    rulesVersion?: number
  }
  events?: ServerEvent[]
  results?: OpResult[]
  devices?: DeviceInfo[]
  role?: Role
  t?: number
  seq?: number
  error?: string
}

export interface ActionRecord {
  key: string
  status: 'pending' | 'confirmed' | 'failed'
  error?: string
  attempts: number
}

const HEARTBEAT_MS = 2000
const DEAD_AFTER_MS = 6000

export class SyncClient {
  private listeners = new Set<() => void>()
  private snap: Snapshot
  private engine!: Engine
  private db: DeviceDB
  private clock: HLC
  private ws: WebSocket | null = null
  private outbox: Op[] = []
  private confirmed: State = emptyState()
  private seq = 0
  private buffer = new Map<number, ServerEvent>()
  private gapSince: number | null = null
  private behindPongs = 0
  private lastPong = 0
  private backoff = 1000
  private reconnectTimer: number | undefined
  private persistTimer: number | undefined
  private emittedAt = new Map<string, number>()

  constructor(readonly identity: Identity) {
    this.db = new DeviceDB(`${identity.userId}-${identity.deviceId}`)
    this.clock = new HLC(identity.deviceId)
    this.snap = {
      ready: false,
      identity,
      connection: 'connecting',
      forcedOffline: false,
      dropNextAction: false,
      role: 'dispatcher',
      seq: 0,
      confirmed: emptyState(),
      view: emptyState(),
      pending: [],
      setAside: [],
      devices: [],
      offlineSince: null,
      lastSyncedAt: null,
      lastSavedAt: null,
      rtt: null,
      syncLatency: null,
      restoreMs: null,
    }
  }

  // ---- store protocol for useSyncExternalStore ------------------------------

  subscribe = (fn: () => void) => {
    this.listeners.add(fn)
    return () => this.listeners.delete(fn)
  }

  getSnapshot = () => this.snap

  private publish(patch: Partial<Snapshot>) {
    this.snap = { ...this.snap, ...patch }
    this.listeners.forEach((l) => l())
  }

  toast(text: string, tone: 'info' | 'warn' | 'error' = 'info') {
    this.publish({ toast: { text, tone, at: Date.now() } })
  }

  // ---- startup: restore from IndexedDB, then connect -------------------------

  async start() {
    try {
      const [engine, confirmed, role, outboxRows, setAside, forced] = await Promise.all([
        Engine.load(),
        this.db.meta.get('confirmed'),
        this.db.meta.get('role'),
        this.db.outbox.orderBy('local').toArray(),
        this.db.setAside.orderBy('at').toArray(),
        this.db.meta.get('forcedOffline'),
      ])
      this.engine = engine
      if (confirmed) {
        const c = confirmed.value as { seq: number; state: State }
        this.confirmed = c.state
        this.seq = c.seq
      }
      this.outbox = outboxRows.map((r) => r.op)
      this.publish({
        role: (role?.value as Role) ?? 'dispatcher',
        setAside,
        forcedOffline: Boolean(forced?.value),
        restoreMs: Math.round(performance.now()),
      })
      this.recompute()
      this.publish({ ready: true })
    } catch (e) {
      this.publish({ error: String(e) })
      return
    }
    window.addEventListener('online', () => this.connect())
    window.addEventListener('offline', () => this.ws?.close())
    window.setInterval(() => this.heartbeat(), HEARTBEAT_MS)
    this.connect()
  }

  private recompute() {
    const { state } = this.engine.applyOps(this.confirmed, this.outbox, this.snap.role)
    this.publish({ view: state, confirmed: this.confirmed, pending: [...this.outbox], seq: this.seq })
  }

  // ---- capture ---------------------------------------------------------------

  /**
   * Record a user action. The engine checks it against the current view
   * first (same rules the server will apply); accepted ops go to IndexedDB
   * before they go on the wire, so a crash between the two loses nothing.
   */
  emit(kind: string, path: string, value: unknown, base?: string): OpResult {
    const op: Op = {
      id: newId('op'),
      userId: this.identity.userId,
      deviceId: this.identity.deviceId,
      hlc: this.clock.now(),
      tier: 'document',
      path,
      kind,
      value,
      ...(base !== undefined ? { base } : {}),
    }
    op.tier = this.engine.tierOf(op) as Op['tier']
    const check = this.engine.wouldApply(this.snap.view, op, this.snap.role)
    if (check.status === 'rejected') {
      this.toast(check.reason ?? 'That change is not allowed', 'warn')
      return check
    }
    this.outbox.push(op)
    this.emittedAt.set(op.id, performance.now())
    this.recompute()
    void this.db.outbox.add({ op }).then(() => {
      this.publish({ lastSavedAt: Date.now() })
      this.send([op])
    })
    return check
  }

  /** Ephemeral UI state: only the latest snapshot is worth keeping. */
  emitUI(ui: Omit<DeviceUI, 'label' | 'at' | 'pending'>) {
    const stale = this.outbox.filter((o) => o.kind === 'ui.set').map((o) => o.id)
    if (stale.length) {
      this.outbox = this.outbox.filter((o) => o.kind !== 'ui.set')
      void this.db.outbox.where('op.id').anyOf(stale).delete()
    }
    const pending = this.outbox.filter((o) => o.tier !== 'ephemeral').length
    this.emit('ui.set', `devices/${this.identity.deviceId}/ui`, {
      ...ui,
      label: this.identity.label,
      pending,
      at: Date.now(),
    } satisfies DeviceUI)
  }

  /** Optimistic check used by the workflow machine's guards. */
  wouldApply(kind: string, path: string, value: unknown): OpResult {
    const op: Op = {
      id: 'probe',
      userId: this.identity.userId,
      deviceId: this.identity.deviceId,
      hlc: '9999999999999:9999:probe',
      tier: 'workflow',
      path,
      kind,
      value,
    }
    return this.engine.wouldApply(this.snap.view, op, this.snap.role)
  }

  // ---- connection ------------------------------------------------------------

  private connect() {
    if (this.snap.forcedOffline || this.ws) return
    window.clearTimeout(this.reconnectTimer)
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/ws?user=${encodeURIComponent(this.identity.userId)}`)
    this.ws = ws
    this.publish({ connection: 'connecting' })
    ws.onopen = async () => {
      // Signed-in mode: the ID token rides in the hello (a WebSocket can't carry headers).
      const token = await getAuth().token()
      if (ws.readyState !== WebSocket.OPEN) return
      ws.send(JSON.stringify({ type: 'hello', deviceId: this.identity.deviceId, label: this.identity.label, lastSeq: this.seq, token: token ?? undefined }))
    }
    ws.onmessage = (e) => this.onMessage(JSON.parse(e.data) as ServerMsg)
    ws.onclose = (e) => {
      if (this.ws !== ws) return
      this.ws = null
      this.publish({ connection: 'offline', offlineSince: this.snap.offlineSince ?? Date.now() })
      if (e.code === 4401) {
        void this.onUnauthorized()
        return
      }
      this.scheduleReconnect()
    }
    ws.onerror = () => ws.close()
  }

  private restoreReported = false

  /** The server refused our sign-in: refresh the token, or sign in again. */
  private async onUnauthorized() {
    const auth = getAuth()
    if (await auth.token(true)) {
      this.scheduleReconnect()
      return
    }
    // Nothing is lost: the outbox is in IndexedDB and is sent after sign-in.
    this.toast('Your sign-in has expired. Please sign in again; your changes are kept on this device.', 'warn')
    if (!this.identity.embedded) window.setTimeout(() => void auth.signIn(), 2500)
  }

  /** Timings for the CloudWatch dashboard (sync latency, restore time). */
  private sendStats(stats: { syncMs?: number; restoreMs?: number }) {
    if (this.ws?.readyState === WebSocket.OPEN && this.snap.connection === 'online') {
      this.ws.send(JSON.stringify({ type: 'stats', ...stats }))
    }
  }

  private scheduleReconnect() {
    if (this.snap.forcedOffline) return
    window.clearTimeout(this.reconnectTimer)
    this.reconnectTimer = window.setTimeout(() => this.connect(), this.backoff)
    this.backoff = Math.min(this.backoff * 2, 10_000)
  }

  private reconnectNow() {
    const ws = this.ws
    this.ws = null
    ws?.close()
    this.backoff = 300
    this.connect()
  }

  private heartbeat() {
    const ws = this.ws
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    if (this.snap.connection === 'online' && Date.now() - this.lastPong > DEAD_AFTER_MS) {
      ws.close() // the socket looks open but nothing comes back: treat as offline
      return
    }
    if (this.gapSince && Date.now() - this.gapSince > 3000) {
      this.reconnectNow() // missed an event: rejoin and catch up from our seq
      return
    }
    ws.send(JSON.stringify({ type: 'ping', t: Date.now() }))
  }

  private send(ops: Op[]) {
    if (this.snap.connection !== 'online' || !this.ws || ops.length === 0) return
    for (let i = 0; i < ops.length; i += 200) {
      this.ws.send(JSON.stringify({ type: 'ops', ops: ops.slice(i, i + 200) }))
    }
  }

  private onMessage(m: ServerMsg) {
    switch (m.type) {
      case 'welcome': {
        const w = m.welcome!
        if (w.rulesVersion && w.rulesVersion !== this.engine.rulesVersion && this.reloadForNewRules(w.rulesVersion)) return
        this.lastPong = Date.now()
        this.backoff = 1000
        // The server's log is behind ours: it was reset (e.g. an in-memory
        // dev server restarted). The server is the source of truth, so adopt
        // its state; pending edits are re-sent and set aside if they no
        // longer apply.
        const serverReset = w.seq < this.seq
        if (w.snapshot && (w.snapshot.seq > this.seq || serverReset)) {
          this.confirmed = w.snapshot.state
          this.seq = w.snapshot.seq
          if (serverReset) this.buffer.clear()
          for (const s of this.buffer.keys()) if (s <= this.seq) this.buffer.delete(s)
          if (serverReset) this.toast('The server was restarted and its data was cleared, so this screen has been reset to match.', 'warn')
        }
        this.publish({ role: w.role, devices: w.devices ?? [], connection: 'online', offlineSince: null })
        if (!this.restoreReported && this.snap.restoreMs != null) {
          this.restoreReported = true
          this.sendStats({ restoreMs: this.snap.restoreMs })
        }
        void this.db.meta.put({ key: 'role', value: w.role })
        this.ingest(w.events ?? [])
        this.recompute()
        this.persistSoon()
        // Whatever piled up offline goes out now, in order.
        this.send(this.outbox)
        this.resumeQueuedActions()
        const waiting = this.outbox.filter((o) => o.tier !== 'ephemeral').length
        if (waiting) this.toast(`Back online · sending ${waiting} saved change${waiting === 1 ? '' : 's'}`)
        break
      }
      case 'events':
        this.ingest(m.events ?? [])
        break
      case 'ack':
        this.onAcks(m.results ?? [])
        break
      case 'pong':
        this.lastPong = Date.now()
        this.publish({ rtt: m.t ? Date.now() - m.t : null })
        // The server is ahead and nothing is buffered: we missed a broadcast.
        if ((m.seq ?? 0) > this.seq && this.buffer.size === 0) {
          if (++this.behindPongs >= 2) this.reconnectNow()
        } else {
          this.behindPongs = 0
        }
        break
      case 'presence':
        this.publish({ devices: m.devices ?? [] })
        break
      case 'role':
        this.publish({ role: m.role! })
        void this.db.meta.put({ key: 'role', value: m.role })
        this.recompute()
        this.toast(`Your role is now ${m.role}`, 'warn')
        break
      case 'error':
        this.toast(m.error ?? 'Server error', 'error')
        break
    }
  }

  /** Apply server events strictly in seq order; buffer anything early. */
  private ingest(evs: ServerEvent[]) {
    for (const ev of evs) if (ev.seq > this.seq) this.buffer.set(ev.seq, ev)
    const ready: ServerEvent[] = []
    while (this.buffer.has(this.seq + 1)) {
      const ev = this.buffer.get(this.seq + 1)!
      this.buffer.delete(ev.seq)
      ready.push(ev)
      this.seq = ev.seq
      this.clock.update(ev.op.hlc)
    }
    this.gapSince = this.buffer.size > 0 ? (this.gapSince ?? Date.now()) : null
    if (!ready.length) return

    this.confirmed = this.engine.replay(this.confirmed, ready)
    const mine = ready.filter((e) => e.op.deviceId === this.identity.deviceId)
    this.settle(mine.map((e) => e.result))
    this.publish({ lastSyncedAt: Date.now() })
    this.recompute()
    this.persistSoon()
  }

  private onAcks(results: OpResult[]) {
    this.settle(results)
    this.recompute()
  }

  /** An op the server has decided on is no longer pending. */
  private settle(results: OpResult[]) {
    const done = new Set(results.map((r) => r.opId))
    const removed = this.outbox.filter((o) => done.has(o.id))
    if (!removed.length) return
    this.outbox = this.outbox.filter((o) => !done.has(o.id))
    void this.db.outbox.where('op.id').anyOf([...done]).delete()

    const t0 = this.emittedAt.get(removed[removed.length - 1].id)
    if (t0 !== undefined) {
      const syncMs = performance.now() - t0
      this.publish({ syncLatency: Math.round(syncMs) })
      this.sendStats({ syncMs })
    }
    removed.forEach((o) => this.emittedAt.delete(o.id))

    const rejected: SetAsideRow[] = []
    for (const r of results) {
      const op = removed.find((o) => o.id === r.opId)
      if (op && r.status === 'rejected' && op.kind !== 'ui.set') rejected.push({ opId: op.id, op, result: r, at: Date.now() })
    }
    if (rejected.length) {
      void this.db.setAside.bulkPut(rejected)
      const setAside = [...this.snap.setAside.filter((s) => !rejected.some((r) => r.opId === s.opId)), ...rejected]
      this.publish({ setAside })
      const perm = rejected.filter((r) => r.result.code === 'permission').length
      this.toast(
        perm
          ? `${perm} change(s) couldn't be applied because your role changed`
          : `${rejected.length} change(s) were set aside: ${rejected[0].result.reason}`,
        'warn',
      )
    }
  }

  private persistSoon() {
    window.clearTimeout(this.persistTimer)
    this.persistTimer = window.setTimeout(() => {
      void this.db.meta.put({ key: 'confirmed', value: { seq: this.seq, state: this.confirmed } })
    }, 250)
  }

  /**
   * The server runs different merge rules than this device's engine (an old
   * cached copy). Views would drift apart, so fetch the current app. Pending
   * edits are safe in IndexedDB and go out after the reload.
   */
  private reloadForNewRules(version: number): boolean {
    const key = `statesync.reloadedFor.${version}`
    try {
      if (sessionStorage.getItem(key)) return false // already tried; don't loop
      sessionStorage.setItem(key, '1')
    } catch {
      return false
    }
    this.toast('A newer version of the app is available. Updating…')
    this.ws?.close()
    setTimeout(() => location.reload(), 600)
    return true
  }

  // ---- demo controls ---------------------------------------------------------

  setForcedOffline(on: boolean) {
    void this.db.meta.put({ key: 'forcedOffline', value: on })
    this.publish({ forcedOffline: on })
    if (on) {
      const ws = this.ws
      this.ws = null
      ws?.close()
      window.clearTimeout(this.reconnectTimer)
      this.publish({ connection: 'offline', offlineSince: Date.now() })
    } else {
      this.backoff = 1000
      this.connect()
    }
  }

  setDropNextAction(on: boolean) {
    this.publish({ dropNextAction: on })
  }

  dismissSetAside(opId?: string) {
    const keep = opId ? this.snap.setAside.filter((s) => s.opId !== opId) : []
    void (opId ? this.db.setAside.delete(opId) : this.db.setAside.clear())
    this.publish({ setAside: keep })
  }

  async resetDevice() {
    this.ws?.close()
    await this.db.delete()
    try {
      localStorage.removeItem(`statesync.hlc.${this.identity.deviceId}`)
    } catch {
      /* ignore */
    }
    location.reload()
  }

  // ---- action ledger ---------------------------------------------------------

  /**
   * intended → sent → confirmed | failed. The idempotency key is created once
   * and reused for every retry from any device, so the server runs the
   * action at most once.
   */
  runAction(action: LedgerEntry['action'], tripId: string) {
    const key = newId('k')
    const r = this.emit('ledger.mark', `ledger/${key}`, { action, tripId, status: 'intended' })
    if (r.status !== 'rejected') void this.sendAction({ key, action, tripId })
  }

  async sendAction(a: { key: string; action: string; tripId: string }) {
    if (this.snap.connection !== 'online') {
      this.toast('You are offline. The request is saved and will go out when you reconnect.', 'warn')
      return
    }
    this.emit('ledger.mark', `ledger/${a.key}`, { action: a.action, tripId: a.tripId, status: 'sent' })
    if (this.snap.dropNextAction) {
      // Demo: the request is lost on the way, as when Wi-Fi drops mid-click.
      this.publish({ dropNextAction: false })
      this.toast('Simulated problem: the request was lost on the way', 'warn')
      return
    }
    try {
      const res = await fetch(`/api/actions?user=${encodeURIComponent(this.identity.userId)}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Idempotency-Key': a.key, ...(await getAuth().headers()) },
        body: JSON.stringify({ ...a, deviceId: this.identity.deviceId }),
      })
      if (res.status === 202) void this.pollAction(a.key)
      else if (!res.ok) this.toast((await res.json().catch(() => ({}))).error ?? `Action failed (${res.status})`, 'error')
    } catch {
      this.toast('No reply from the depot. You can check on it or retry: it will never be sent twice.', 'warn')
    }
  }

  /** Ask the server whether it ever received this key. */
  async checkAction(key: string): Promise<ActionRecord | null | 'unreachable'> {
    try {
      const res = await fetch(`/api/actions/${encodeURIComponent(key)}?user=${encodeURIComponent(this.identity.userId)}`, {
        headers: await getAuth().headers(),
      })
      if (res.status === 404) return null
      if (!res.ok) return 'unreachable'
      return (await res.json()) as ActionRecord
    } catch {
      return 'unreachable'
    }
  }

  private async pollAction(key: string) {
    for (let i = 0; i < 30; i++) {
      await new Promise((r) => setTimeout(r, 1000))
      const rec = await this.checkAction(key)
      if (rec && rec !== 'unreachable' && rec.status !== 'pending') return
    }
  }

  /** Actions this device queued while offline are sent once it reconnects. */
  private resumeQueuedActions() {
    for (const e of Object.values(this.snap.view.ledger)) {
      if (e.status === 'intended' && e.device === this.identity.deviceId) void this.sendAction(e)
    }
  }

  // ---- timeline --------------------------------------------------------------

  async loadTimeline(): Promise<{ events: ServerEvent[]; frames: State[] }> {
    const res = await fetch(`/api/events?user=${encodeURIComponent(this.identity.userId)}&after=0&limit=3000`, {
      headers: await getAuth().headers(),
    })
    if (!res.ok) throw new Error(`timeline: ${res.status}`)
    const { events } = (await res.json()) as { events: ServerEvent[] }
    return { events, frames: this.engine.replayFrames(events) }
  }
}
