// TypeScript mirror of server/internal/engine/types.go. The engine itself
// runs as WebAssembly; these types only describe the JSON it exchanges.

export type Tier = 'ephemeral' | 'workflow' | 'document' | 'critical' | 'action' | 'system'
export type Role = 'viewer' | 'planner' | 'dispatcher'
export type OpStatus = 'applied' | 'rejected' | 'conflict'

export const STEPS = ['tanker', 'driver', 'route', 'review', 'dispatch'] as const
export type Step = (typeof STEPS)[number]

export const STEP_LABELS: Record<Step, string> = {
  tanker: 'Choose tanker',
  driver: 'Assign driver',
  route: 'Set route',
  review: 'Review',
  dispatch: 'Dispatch',
}

export interface Op {
  id: string
  userId: string
  deviceId: string
  hlc: string
  tier: Tier
  path: string
  kind: string
  value?: unknown
  base?: string
}

export interface OpResult {
  opId: string
  status: OpStatus
  reason?: string
  code?: string
  conflictId?: string
}

export interface ServerEvent {
  seq: number
  op: Op
  result: OpResult
  at: string
}

export interface Field {
  value: unknown
  hlc: string
  by: string
}

export interface Stop {
  id: string
  name: string
  order: number
  addHlc: string
  removeHlc?: string
  updHlc: string
  by: string
}

export interface Candidate {
  value: unknown
  hlc: string
  by: string
  opId?: string
  stored: boolean
}

export interface Conflict {
  id: string
  field: string
  candidates: Candidate[]
}

export interface Trip {
  id: string
  name: string
  createdHlc: string
  createdBy: string
  step: Step
  stepHlc: string
  status: 'planning' | 'dispatched'
  dispatchKey?: string
  fields: Record<string, Field>
  stops: Record<string, Stop>
  conflicts: Conflict[]
}

export interface DeviceUIRecord {
  deviceId: string
  ui: DeviceUI
  hlc: string
}

/** Everything a device captures about "where the user is". */
export interface DeviceUI {
  label: string
  view: 'trips' | 'trip' | 'timeline'
  tripId?: string
  step?: Step
  scrollY?: number
  panel?: string
  draftStop?: string
  draftFuel?: string
  pending?: number
  at: number
}

export type LedgerStatus = 'intended' | 'sent' | 'confirmed' | 'failed'

export interface LedgerEntry {
  key: string
  action: 'dispatch' | 'notify_driver'
  tripId: string
  status: LedgerStatus
  device: string
  hlc: string
  result?: { message?: string; reference?: string; alreadyDispatched?: boolean; dispatchKey?: string }
  error?: string
  retries: number
}

export interface State {
  trips: Record<string, Trip>
  devices: Record<string, DeviceUIRecord>
  ledger: Record<string, LedgerEntry>
}

export interface DeviceInfo {
  id: string
  userId: string
  label: string
  lastSeenSeq: number
  online: boolean
  lastSeenAt: string
}

export const emptyState = (): State => ({ trips: {}, devices: {}, ledger: {} })

export const activeStops = (t: Trip): Stop[] =>
  Object.values(t.stops)
    .filter((s) => s.addHlc > (s.removeHlc ?? ''))
    .sort((a, b) => a.order - b.order || (a.id < b.id ? -1 : 1))

export const str = (t: Trip | undefined, f: string): string => (t?.fields[f]?.value as string) ?? ''
export const num = (t: Trip | undefined, f: string): number => (t?.fields[f]?.value as number) ?? 0
