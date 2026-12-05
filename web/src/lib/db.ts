import Dexie, { type Table } from 'dexie'
import type { Op, OpResult, State } from './types'

export interface OutboxRow {
  local?: number // auto-increment: insertion order
  op: Op
}

export interface SetAsideRow {
  opId: string
  op: Op
  result: OpResult
  at: number
}

export interface MetaRow {
  key: string
  value: unknown
}

export interface ConfirmedRow {
  seq: number
  state: State
}

/**
 * One IndexedDB database per device id, so two windows acting as two
 * devices on one machine never share an outbox.
 *
 * - outbox:   ops not yet acknowledged by the server (written before sending)
 * - meta:     confirmed state + seq, role, label
 * - setAside: ops the server refused (e.g. role changed while offline)
 */
export class DeviceDB extends Dexie {
  outbox!: Table<OutboxRow, number>
  meta!: Table<MetaRow, string>
  setAside!: Table<SetAsideRow, string>

  constructor(deviceId: string) {
    super(`statesync-${deviceId}`)
    this.version(1).stores({
      outbox: '++local, op.id',
      meta: 'key',
      setAside: 'opId, at',
    })
  }
}
