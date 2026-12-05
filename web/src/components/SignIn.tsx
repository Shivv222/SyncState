import { useState } from 'react'
import type { Auth } from '../lib/auth'

/** Shown when the server requires sign-in and this browser has none yet. */
export function SignIn({ auth, error, embedded }: { auth: Auth; error: string | null; embedded: boolean }) {
  const [busy, setBusy] = useState(false)
  const online = navigator.onLine
  return (
    <div className="flex min-h-screen items-center justify-center bg-slate-50 p-4">
      <div className="w-full max-w-sm overflow-hidden rounded-2xl border border-slate-200/80 bg-white shadow-card">
        <div className="h-1.5 bg-gradient-to-r from-brand-700 to-brand-400" />
        <div className="p-6">
          <div className="flex items-center gap-2.5">
            <img src="/icon.svg" alt="" className="h-10 w-10 rounded-xl shadow-sm" />
            <div className="leading-tight">
              <div className="text-base font-bold tracking-tight text-slate-900">StateSync</div>
              <div className="text-xs text-slate-500">Fuel dispatch planning</div>
            </div>
          </div>
          <h1 className="mt-5 text-lg font-semibold text-slate-900">Sign in to continue</h1>
          <p className="mt-1 text-sm text-slate-600">
            Use the same account on your laptop and tablet. Your trips follow you, even after losing internet.
          </p>
          {error && <p className="mt-3 rounded-lg bg-rose-50 px-3 py-2 text-sm text-rose-700">{error}</p>}
          {embedded ? (
            <p className="mt-4 text-sm text-slate-600">Sign in from the main window first, then reopen the side-by-side view.</p>
          ) : online ? (
            <button
              disabled={busy}
              onClick={() => {
                setBusy(true)
                void auth.signIn()
              }}
              className="mt-5 w-full rounded-xl bg-brand-600 px-4 py-2.5 text-sm font-semibold text-white shadow-sm transition hover:bg-brand-700 disabled:opacity-60"
            >
              {busy ? 'Opening sign-in…' : 'Sign in or create an account'}
            </button>
          ) : (
            <p className="mt-4 rounded-lg bg-amber-50 px-3 py-2 text-sm text-amber-800">
              You are offline. Connect to the internet once to sign in; after that the app works offline too.
            </p>
          )}
        </div>
      </div>
    </div>
  )
}
