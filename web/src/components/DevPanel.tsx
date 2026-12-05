import { useEffect, useState } from 'react'
import { getAuth } from '../lib/auth'
import { useClient, useSync } from '../lib/useSync'
import { cx } from './ui'

function Toggle({ on, onChange, label, hint }: { on: boolean; onChange: (v: boolean) => void; label: string; hint: string }) {
  return (
    <label className="flex cursor-pointer items-start gap-3">
      <button
        role="switch"
        aria-checked={on}
        onClick={() => onChange(!on)}
        className={cx('relative mt-0.5 h-5 w-9 shrink-0 rounded-full transition', on ? 'bg-amber-500' : 'bg-slate-300 dark:bg-slate-700')}
      >
        <span className={cx('absolute top-0.5 h-4 w-4 rounded-full bg-white shadow transition', on ? 'left-4' : 'left-0.5')} />
      </button>
      <span>
        <span className="block text-sm font-medium">{label}</span>
        <span className="block text-xs text-slate-500">{hint}</span>
      </span>
    </label>
  )
}

/** "Simulate problems": cut the network, lose a request. */
export function DevPanel() {
  const client = useClient()
  const s = useSync()
  const [metrics, setMetrics] = useState<Record<string, number> | null>(null)
  useEffect(() => {
    const load = () =>
      fetch('/api/metrics')
        .then((r) => r.json())
        .then(setMetrics)
        .catch(() => setMetrics(null))
    load()
    const t = setInterval(load, 3000)
    return () => clearInterval(t)
  }, [])

  const stat = (k: string, v: string) => (
    <div className="rounded-lg bg-slate-100 px-2.5 py-1.5 dark:bg-slate-800">
      <div className="text-[10px] uppercase tracking-wide text-slate-500">{k}</div>
      <div className="font-mono text-sm font-semibold">{v}</div>
    </div>
  )

  return (
    <div className="fixed inset-x-0 bottom-0 z-30 max-h-[70vh] overflow-y-auto border-t border-slate-200 bg-white/95 shadow-2xl backdrop-blur dark:border-slate-800 dark:bg-slate-900/95">
      <div className="mx-auto max-w-6xl px-4 py-4">
        <p className="mb-3 text-xs font-semibold uppercase tracking-wide text-slate-500">Simulate real-world problems on this device</p>
        <div className="grid gap-5 md:grid-cols-2">
          <Toggle on={s.forcedOffline} onChange={(v) => client.setForcedOffline(v)} label="📶 Turn off internet" hint="Like walking into a basement. Keep working; changes wait on this device." />
          <Toggle on={s.dropNextAction} onChange={(v) => client.setDropNextAction(v)} label="📦 Lose my next request" hint="Your next Dispatch goes out but the reply never comes back. Then try Retry." />
        </div>
        <details className="mt-4 text-xs text-slate-500">
          <summary className="cursor-pointer select-none">Technical numbers · start over</summary>
          <div className="mt-2 flex flex-wrap items-start gap-4">
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-6">
              {stat('events', String(s.seq))}
              {stat('pending', String(s.pending.filter((o) => o.tier !== 'ephemeral').length))}
              {stat('rtt', s.rtt != null ? `${s.rtt}ms` : '—')}
              {stat('sync', s.syncLatency != null ? `${s.syncLatency}ms` : '—')}
              {stat('restore', s.restoreMs != null ? `${s.restoreMs}ms` : '—')}
              {stat('conflicts', metrics ? String(metrics.ops_conflict) : '—')}
            </div>
            <div className="flex flex-col gap-1">
              <button className="text-left font-medium text-rose-600 hover:underline" onClick={() => confirm('Erase what this device has stored? (Synced data stays on the server.)') && void client.resetDevice()}>
                Clear this device’s storage
              </button>
              {!client.identity.embedded && !getAuth().enabled && (
              <button
                className="text-left font-medium text-rose-600 hover:underline"
                onClick={() => {
                  if (!confirm('Start a brand-new empty session? Your current trips stay in the old one.')) return
                  localStorage.removeItem('statesync.user')
                  location.href = location.pathname
                }}
              >
                Start a fresh session
              </button>
              )}
            </div>
          </div>
        </details>
      </div>
    </div>
  )
}
