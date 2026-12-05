import QRCode from 'qrcode'
import { useEffect, useState } from 'react'
import { getAuth } from '../lib/auth'
import { useClient } from '../lib/useSync'
import { Button } from './ui'

const isLocal = (h: string) => h === 'localhost' || h === '127.0.0.1' || h === '[::1]'

// Prefer the home Wi-Fi style address over virtual adapters (WSL, Hyper-V).
const rank = (ip: string) => (ip.startsWith('192.168.') ? 0 : ip.startsWith('10.') ? 1 : 2)

/** The address another device should open to join this session. */
function useJoinUrl(userId: string): { url: string | null; lan: boolean } {
  const [base, setBase] = useState<string | null>(isLocal(location.hostname) ? null : location.origin)
  const [lan, setLan] = useState(false)
  useEffect(() => {
    if (!isLocal(location.hostname)) return
    fetch('/api/lan')
      .then((r) => r.json())
      .then((d: { ips: string[] }) => {
        const ip = [...d.ips].sort((a, b) => rank(a) - rank(b))[0]
        setLan(Boolean(ip))
        setBase(ip ? `${location.protocol}//${ip}${location.port ? `:${location.port}` : ''}` : location.origin)
      })
      .catch(() => setBase(location.origin))
  }, [])
  // Signed-in mode: the other device signs in to the same account instead.
  const query = getAuth().enabled ? '' : `?user=${encodeURIComponent(userId)}`
  return { url: base ? `${base}/${query}` : null, lan }
}

export function ShareDialog({ onClose }: { onClose: () => void }) {
  const client = useClient()
  const { url, lan } = useJoinUrl(client.identity.userId)
  const [qr, setQr] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    if (url) void QRCode.toDataURL(url, { margin: 1, width: 220 }).then(setQr)
  }, [url])
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const copy = () => {
    if (!url) return
    void navigator.clipboard?.writeText(url).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    })
  }

  const splitUrl = `${location.pathname}?view=split&user=${encodeURIComponent(client.identity.userId)}`

  return (
    <div className="fixed inset-0 z-50 flex items-end justify-center bg-slate-950/50 p-4 sm:items-center" onClick={onClose}>
      <div role="dialog" aria-label="Use another device" className="w-full max-w-lg rounded-2xl bg-white p-5 shadow-2xl dark:bg-slate-900" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-start">
          <div>
            <h2 className="text-lg font-bold text-slate-900 dark:text-white">Use another device</h2>
            <p className="text-sm text-slate-500">This app shines with two screens: start on one, carry on from the other.</p>
          </div>
          <button onClick={onClose} className="ml-auto px-2 text-xl leading-none text-slate-400 hover:text-slate-700" aria-label="Close">
            ×
          </button>
        </div>

        <div className="mt-4 grid gap-4 sm:grid-cols-[auto_1fr]">
          <div className="flex h-[180px] w-[180px] items-center justify-center self-center rounded-xl border border-slate-200 bg-white p-2 justify-self-center dark:border-slate-700">
            {qr ? <img src={qr} alt="QR code to open this session on another device" className="h-full w-full" /> : <span className="text-xs text-slate-400">…</span>}
          </div>
          <div className="space-y-2 text-sm">
            <div className="font-semibold">📱 Phone or tablet</div>
            <p className="text-slate-600 dark:text-slate-300">
              {getAuth().enabled
                ? 'Scan the code with your camera, then sign in with the same account.'
                : 'Scan the code with your camera. You will join this same session as a new device.'}
            </p>
            {lan && <p className="text-xs text-amber-700 dark:text-amber-400">The phone must be on the same Wi-Fi as this computer.</p>}
            <div className="flex gap-2">
              <input readOnly value={url ?? ''} className="min-w-0 flex-1 rounded-lg border border-slate-300 bg-slate-50 px-2 py-1 font-mono text-xs dark:border-slate-700 dark:bg-slate-950" onFocus={(e) => e.target.select()} />
              <Button className="px-2 py-1 text-xs" onClick={copy}>
                {copied ? 'Copied' : 'Copy'}
              </Button>
            </div>
          </div>
        </div>

        <div className="mt-5 rounded-xl bg-slate-50 p-4 dark:bg-slate-800/60">
          <div className="text-sm font-semibold">💻 Only have this computer?</div>
          <p className="mt-0.5 text-sm text-slate-600 dark:text-slate-300">Show two devices side by side in this window. Each half has its own storage and its own internet switch.</p>
          <a href={splitUrl} className="mt-3 inline-flex rounded-lg bg-brand-600 px-3.5 py-2 text-sm font-medium text-white shadow-sm hover:bg-brand-700">
            Open side by side
          </a>
        </div>
      </div>
    </div>
  )
}
