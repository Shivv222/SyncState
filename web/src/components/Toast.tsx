import { useEffect, useState } from 'react'
import { useSync } from '../lib/useSync'
import { cx } from './ui'

export function Toast({ raised }: { raised: boolean }) {
  const { toast } = useSync()
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    if (!toast) return
    setVisible(true)
    const t = setTimeout(() => setVisible(false), toast.tone === 'info' ? 3000 : 5000)
    return () => clearTimeout(t)
  }, [toast])
  if (!toast || !visible) return null
  return (
    <div
      role="status"
      className={cx(
        'fixed left-1/2 z-40 flex w-[calc(100%-2rem)] max-w-md -translate-x-1/2 items-start gap-3 rounded-lg px-4 py-2.5 text-sm shadow-lg',
        raised ? 'bottom-64 md:bottom-44' : 'bottom-4',
        toast.tone === 'error' ? 'bg-rose-600 text-white' : toast.tone === 'warn' ? 'bg-amber-500 text-slate-950' : 'bg-slate-900 text-white dark:bg-slate-100 dark:text-slate-900',
      )}
    >
      <span className="flex-1">{toast.text}</span>
      <button onClick={() => setVisible(false)} className="opacity-60 hover:opacity-100" aria-label="Dismiss">
        ✕
      </button>
    </div>
  )
}
