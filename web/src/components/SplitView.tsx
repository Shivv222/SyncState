/**
 * Two devices in one window: each frame is a separate device (own id, own
 * IndexedDB, own network switch) in the same user's session.
 */
export function SplitView({ userId }: { userId: string }) {
  const frame = (device: string, label: string) =>
    `${location.pathname}?embed=1&device=${device}&label=${encodeURIComponent(label)}&user=${encodeURIComponent(userId)}`
  const exit = `${location.pathname}?user=${encodeURIComponent(userId)}`
  return (
    <div className="flex h-screen flex-col bg-slate-100 dark:bg-slate-950">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 bg-brand-700 px-4 py-2 text-sm text-white">
        <span className="font-semibold">Two devices, side by side</span>
        <span className="hidden text-brand-100 md:inline">Each half is a separate device. Cut one’s internet with “Simulate problems”.</span>
        <a href={exit} className="ml-auto rounded-md bg-white/10 px-2.5 py-1 text-xs font-medium hover:bg-white/20">
          Back to one screen
        </a>
      </div>
      <div className="grid min-h-0 flex-1 grid-rows-2 gap-2 p-2 md:grid-cols-2 md:grid-rows-1">
        {[
          ['split-laptop', 'Laptop (left)', '💻'],
          ['split-tablet', 'Tablet (right)', '📱'],
        ].map(([id, label, icon]) => (
          <div key={id} className="flex min-h-0 flex-col overflow-hidden rounded-xl bg-white shadow-lg dark:bg-slate-900">
            <div className="border-b border-slate-200 px-3 py-1 text-xs font-semibold text-slate-600 dark:border-slate-800 dark:text-slate-300">
              {icon} {label}
            </div>
            <iframe title={label} src={frame(id, label)} className="min-h-0 w-full flex-1" />
          </div>
        ))}
      </div>
    </div>
  )
}
