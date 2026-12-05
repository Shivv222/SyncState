import { createContext, useContext, useSyncExternalStore } from 'react'
import type { Snapshot, SyncClient } from './sync'

export const SyncContext = createContext<SyncClient | null>(null)

export function useClient(): SyncClient {
  const c = useContext(SyncContext)
  if (!c) throw new Error('SyncContext missing')
  return c
}

export function useSync(): Snapshot {
  const c = useClient()
  return useSyncExternalStore(c.subscribe, c.getSnapshot)
}
