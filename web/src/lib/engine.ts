// Loads the Go merge engine (server/cmd/wasm) compiled to WebAssembly.
// The browser and the server run the same code, so an optimistic view
// computed here can never disagree with what the server decides.

import type { Op, OpResult, Role, ServerEvent, State } from './types'

interface RawEngine {
  applyOps(state: string, ops: string, role: string): string
  replay(state: string, events: string): string
  replayFrames(events: string): string
  tierOf(op: string): string
  rulesVersion: number
}

declare global {
  interface Window {
    Go: new () => { importObject: WebAssembly.Imports; run(i: WebAssembly.Instance): Promise<void> }
    StateSyncEngine?: RawEngine
    __stateSyncEngineReady?: () => void
  }
}

function loadScript(src: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const el = document.createElement('script')
    el.src = src
    el.onload = () => resolve()
    el.onerror = () => reject(new Error(`failed to load ${src}`))
    document.head.appendChild(el)
  })
}

function parse<T>(raw: string): T {
  const out = JSON.parse(raw)
  if (out && typeof out === 'object' && 'error' in out && Object.keys(out).length === 1) {
    throw new Error(`engine: ${out.error}`)
  }
  return out as T
}

export class Engine {
  private constructor(private readonly raw: RawEngine) {}

  static async load(): Promise<Engine> {
    if (!window.Go) await loadScript('/wasm_exec.js')
    const ready = new Promise<void>((resolve) => (window.__stateSyncEngineReady = resolve))
    const go = new window.Go()
    // no-cache: revalidate with the server so a stale engine is never used
    // (the service worker still answers from its precache when offline).
    const bytes = await (await fetch('/engine.wasm', { cache: 'no-cache' })).arrayBuffer()
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject)
    void go.run(instance)
    await ready
    return new Engine(window.StateSyncEngine!)
  }

  /** Confirmed state + pending ops → what this device shows. */
  applyOps(state: State, ops: Op[], role: Role): { state: State; results: OpResult[] } {
    return parse(this.raw.applyOps(JSON.stringify(state), JSON.stringify(ops), role))
  }

  /** Fold ordered server events into a state. */
  replay(state: State, events: ServerEvent[]): State {
    return parse(this.raw.replay(JSON.stringify(state), JSON.stringify(events)))
  }

  /** One rebuilt state per event, for the session timeline. */
  replayFrames(events: ServerEvent[]): State[] {
    return parse(this.raw.replayFrames(JSON.stringify(events)))
  }

  /** Would this op be accepted on top of state? Used by workflow guards. */
  wouldApply(state: State, op: Op, role: Role): OpResult {
    return this.applyOps(state, [op], role).results[0]
  }

  /** Which version of the merge rules this engine implements. */
  get rulesVersion(): number {
    return this.raw.rulesVersion
  }

  tierOf(op: Op): string {
    return this.raw.tierOf(JSON.stringify(op))
  }
}
