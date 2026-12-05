import { hlcTime } from './hlc'
import type { DeviceInfo, Op, State } from './types'

export const FIELD_LABELS: Record<string, string> = { depot: 'depot', tanker: 'tanker', driver: 'driver', fuelQty: 'fuel quantity', notes: 'notes' }

export function fieldValue(field: string, v: unknown): string {
  if (field === 'fuelQty' && typeof v === 'number') return litres(v)
  if (v === '' || v === undefined || v === null) return '(empty)'
  return String(v)
}

/** One-line description of an op, for the timeline and set-aside list. */
export function describeOp(op: Op): string {
  const [, tripId, field] = op.path.split('/')
  const v = (op.value ?? {}) as Record<string, unknown>
  switch (op.kind) {
    case 'trip.create':
      return `Created trip ${tripId}`
    case 'field.set':
      return `Set ${FIELD_LABELS[field] ?? field} to ${fieldValue(field, op.value)}`
    case 'stop.add':
      return `Stop ${String(v.name)} (position ${String(v.order)})`
    case 'stop.remove':
      return `Removed a stop`
    case 'step.set':
      return `Moved ${String(v.from)} → ${String(v.to)}`
    case 'conflict.resolve':
      return `Chose ${fieldValue(String(v.field), v.value)} for ${FIELD_LABELS[String(v.field)] ?? v.field}`
    case 'ui.set':
      return `Was on ${String(v.view ?? '')}${v.tripId ? ` · ${String(v.tripId)}` : ''}${v.step ? ` · ${String(v.step)}` : ''}`
    case 'ledger.mark':
      return `${v.action === 'dispatch' ? 'Dispatch' : 'Notify driver'} → ${String(v.status)}`
    case 'trip.dispatch':
      return `Trip ${tripId} dispatched`
    default:
      return op.kind
  }
}

export const litres = (n: number) => `${n.toLocaleString('en-US')} L`

export function ago(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s}s`
  const m = Math.round(s / 60)
  if (m < 60) return `${m}m`
  return `${Math.round(m / 60)}h`
}

export const clock = (ms: number) =>
  new Date(ms).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' })

export const hlcClock = (hlc: string) => clock(hlcTime(hlc))

/** Human name for a device id, from presence or its last UI snapshot. */
export function deviceLabel(id: string, devices: DeviceInfo[], state: State): string {
  if (id === 'server') return 'Server'
  return devices.find((d) => d.id === id)?.label || state.devices[id]?.ui?.label || id
}
