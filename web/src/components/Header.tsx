import { useEffect, useState } from 'react'
import { getAuth } from '../lib/auth'
import { ago } from '../lib/format'
import { useClient, useSync } from '../lib/useSync'
import { Badge, cx } from './ui'

const navBtn =
  'inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-sm font-semibold transition duration-150 hover:-translate-y-px active:translate-y-0 active:scale-95 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-500/50'

export type View ='trips' | 'trip' | 'timeline'

export function ConnectionBadge() {
  const s = useSync()
  const [, tick] = useState(0)
  useEffect(() => {
    const t = setInterval(() => tick((n) => n + 1), 1000)
    return () => clearInterval(t)
  }, [])
  const pending = s.pending.filter((o) => o.tier !== 'ephemeral').length

  if (s.connection === 'online') {
    return pending ? (
      <Badge tone="sky" dot>
        Syncing {pending} change{pending === 1 ? '' : 's'}…
      </Badge>
    ) : (
      <Badge tone="green" dot>
        Online · synced
      </Badge>
    )
  }
  if (s.connection === 'connecting' && !s.offlineSince) return <Badge dot>Connecting…</Badge>
  return (
    <span title={s.offlineSince ? `Offline for ${ago(Date.now() - s.offlineSince)}. Changes are kept on this device and sync when it reconnects.` : undefined}>
      <Badge tone="amber" dot>
        Offline · {pending ? `${pending} change${pending === 1 ? '' : 's'} waiting` : 'saved on this device'}
      </Badge>
    </span>
  )
}

export function Header({ view, onNav, devOpen, onToggleDev, onShare }: { view: View; onNav: (v: View) => void; devOpen: boolean; onToggleDev: () => void; onShare: () => void }) {
  const client = useClient()
  const auth = getAuth()
  const account = auth.enabled ? auth.user : null
  const tab = (v: View, label: string) => {
    const active = view === v || (v === 'trips' && view === 'trip')
    return (
      <button
        onClick={() => onNav(v)}
        aria-current={active ? 'page' : undefined}
        className={cx(
          '-mb-px border-b-2 px-1 pb-3 pt-3.5 text-sm font-medium transition',
          active
            ? 'border-brand-600 text-brand-700 dark:border-brand-400 dark:text-brand-300'
            : 'border-transparent text-slate-500 hover:border-slate-300 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200',
        )}
      >
        {label}
      </button>
    )
  }
  return (
    <header className="sticky top-0 z-20 border-b border-slate-300/60 bg-slate-200/60 shadow-[0_1px_12px_rgb(15_23_42/0.06)] backdrop-blur-xl backdrop-saturate-150">
      <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-8 gap-y-2 px-4">
        <div className="flex items-center gap-2.5 py-2.5">
          <img src="/icon.svg" alt="" className="h-9 w-9 rounded-xl shadow-sm" />
          <div className="leading-tight">
            <div className="text-[15px] font-bold tracking-tight text-slate-900 dark:text-white">StateSync</div>
            <div className="text-[11px] text-slate-500">Fuel dispatch planning</div>
          </div>
        </div>
        <nav className="flex gap-6 self-end">
          {tab('trips', 'Trips')}
          {tab('timeline', 'History')}
        </nav>
        <div className="ml-auto flex flex-wrap items-center gap-2 py-2.5">
          <ConnectionBadge />
          <span className="hidden items-center gap-1.5 rounded-full bg-white/70 px-2.5 py-0.5 text-xs font-medium text-slate-600 ring-1 ring-slate-300/60 sm:inline-flex dark:bg-slate-800 dark:text-slate-300" title={`device id: ${client.identity.deviceId}`}>
            {client.identity.label}
          </span>
          {!client.identity.embedded && (
            <button onClick={onShare} className={cx(navBtn, 'bg-gradient-to-b from-brand-500 to-brand-600 text-white shadow-md shadow-brand-600/30 ring-1 ring-brand-700/20 hover:from-brand-600 hover:to-brand-700 hover:shadow-lg hover:shadow-brand-600/40')}>
              📱 Use another device
            </button>
          )}
          <button
            onClick={onToggleDev}
            aria-expanded={devOpen}
            className={cx(
              navBtn,
              devOpen
                ? 'bg-gradient-to-b from-amber-400 to-amber-500 text-amber-950 shadow-md shadow-amber-500/40 ring-2 ring-amber-300 ring-offset-1 ring-offset-slate-200'
                : 'bg-amber-50 text-amber-800 shadow-sm ring-1 ring-amber-300 hover:bg-amber-100 hover:shadow-md hover:shadow-amber-500/20',
            )}
          >
            ⚡ Simulate problems
            {devOpen && <span className="rounded-md bg-amber-950/80 px-1.5 py-px text-[10px] font-bold tracking-wide text-amber-100">ON</span>}
          </button>
          {account && !client.identity.embedded && (
            <span className="flex items-center gap-2 pl-1 text-xs text-slate-600">
              <span className="hidden max-w-[14rem] truncate lg:inline" title={account.email}>
                {account.email ?? 'Signed in'}
              </span>
              <button onClick={() => auth.signOut()} className="rounded-lg px-2 py-1 font-medium text-slate-600 ring-1 ring-slate-300/70 transition hover:bg-white/70 hover:text-slate-900">
                Sign out
              </button>
            </span>
          )}
        </div>
      </div>
    </header>
  )
}
